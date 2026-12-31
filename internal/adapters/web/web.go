// Package web is the browser UI under /web/: OIDC login, devices and collections.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"html"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

var (
	//go:embed templates/*.html
	templateFS embed.FS
	//go:embed static/style.css
	styleCSS []byte
	//go:embed static/literata.woff2
	literataWOFF2 []byte
	//go:embed static/htmx.min.js
	htmxJS []byte
	//go:embed static/favicon.svg
	faviconSVG []byte
	//go:embed static/complete.js
	completeJS []byte
	//go:embed static/timezone.js
	timezoneJS []byte
)

// Static files are served with a long cache: their URLs carry a hash of
// their content, and the stylesheet's reference to the font carries the font's.
var (
	fontURL     = "/web/static/literata.woff2?v=" + version(literataWOFF2)
	css         = bytes.ReplaceAll(styleCSS, []byte("/web/static/literata.woff2"), []byte(fontURL))
	styleURL    = "/web/static/style.css?v=" + version(css)
	htmxURL     = "/web/static/htmx.min.js?v=" + version(htmxJS)
	iconURL     = "/web/static/favicon.svg?v=" + version(faviconSVG)
	completeURL = "/web/static/complete.js?v=" + version(completeJS)
	timezoneURL = "/web/static/timezone.js?v=" + version(timezoneJS)
)

// zoneCookie is written by timezone.js.
const zoneCookie = "tz"

const staticCache = "public, max-age=31536000, immutable"

func version(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

const csp = "default-src 'self'; frame-ancestors 'none'; form-action 'self'"

// Config is the UI's configuration. URL and DeviceURL are https origins;
// HTTPClient talks to the issuer; required.
type Config struct {
	URL, DeviceURL, Issuer, ClientID, ClientSecret string
	HTTPClient                                     *http.Client
}

type server struct {
	cfg     Config
	manage  *hub.ManageService
	imp     *importing.Service // nil: no Adobe import
	fw      *firmware.Bridge   // nil: no firmware updates
	polls   *hub.ManualPolls
	log     *slog.Logger
	locales *locales
	pages   map[*locale]map[string]*template.Template // cloned for each render, never executed
	paris   *time.Location

	mu   sync.Mutex
	prov *oidc.Provider // built on the first successful discovery
}

// New returns the handler of /web and /web/…. imp is nil without Adobe import,
// fw without firmware updates.
func New(cfg Config, manage *hub.ManageService, imp *importing.Service, fw *firmware.Bridge, polls *hub.ManualPolls, log *slog.Logger) (http.Handler, error) {
	if cfg.HTTPClient == nil {
		return nil, errors.New("web: Config.HTTPClient is required")
	}
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		panic(err) // cmd imports time/tzdata
	}
	catalogs, err := fs.Sub(localeFS, "locales")
	if err != nil {
		return nil, err
	}
	ls, err := loadLocales(catalogs)
	if err != nil {
		return nil, err
	}
	s := &server{cfg: cfg, manage: manage, imp: imp, fw: fw, polls: polls, log: log, locales: ls, pages: map[*locale]map[string]*template.Template{}, paris: paris}
	for _, l := range ls.list {
		funcs := template.FuncMap{
			"t":        l.t,
			"lang":     l.lang,
			"date":     func(time.Time, string) string { panic("web: date is bound to the visitor's zone by renderPart") },
			"styleURL": func() string { return styleURL }, "htmxURL": func() string { return htmxURL }, "iconURL": func() string { return iconURL }, "completeURL": func() string { return completeURL }, "timezoneURL": func() string { return timezoneURL },
			"percent": l.percent, "plural": l.plural, "repeatName": l.repeatName, "join": join,
			"statusText": func(f hub.StatusFilter) string { return statusText(l, f) }, "canImport": s.canImport,
		}
		s.pages[l] = map[string]*template.Template{}
		for _, name := range []string{"home", "message", "devices_new", "device_token", "device_revoke", "library_form", "library_delete", "group_form", "group_delete", "order", "config", "import", "import_delete"} {
			s.pages[l][name] = template.Must(template.New("").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+name+".html"))
		}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /web", http.RedirectHandler("/web/", http.StatusSeeOther))
	mux.HandleFunc("GET /web/{$}", s.authed(s.handleHome))
	mux.HandleFunc("GET /web/config", s.authed(s.handleConfig))
	mux.HandleFunc("POST /web/poll", s.authed(s.handlePoll))
	mux.HandleFunc("GET /web/poll", s.authed(s.handlePollState))
	mux.HandleFunc("POST /web/firmware/refresh", s.authed(s.withFirmware(s.handleFirmwareRefresh)))
	mux.HandleFunc("GET /web/firmware", s.authed(s.withFirmware(s.handleFirmware)))
	mux.HandleFunc("GET /web/devices/new", s.authed(s.handleNewDevice))
	mux.HandleFunc("POST /web/devices", s.authed(s.handleAddDevice))
	mux.HandleFunc("GET /web/devices/{id}/revoke", s.authed(s.handleRevokeDevice))
	mux.HandleFunc("POST /web/devices/{id}/revoke", s.authed(s.handleRevokeDevice))
	mux.HandleFunc("GET /web/libraries/new", s.authed(s.handleLibraryForm))
	mux.HandleFunc("POST /web/libraries/new", s.authed(s.handleLibraryForm)) // the form posts to its own URL
	mux.HandleFunc("GET /web/libraries/{id}", s.authed(s.handleLibraryForm))
	mux.HandleFunc("POST /web/libraries/{id}", s.authed(s.handleLibraryForm))
	mux.HandleFunc("POST /web/libraries/new/preview", s.authed(s.handleLivePreview))
	mux.HandleFunc("POST /web/libraries/{id}/preview", s.authed(s.handleLivePreview))
	mux.HandleFunc("GET /web/libraries/{id}/delete", s.authed(s.handleDeleteLibrary))
	mux.HandleFunc("POST /web/libraries/{id}/delete", s.authed(s.handleDeleteLibrary))
	mux.HandleFunc("GET /web/groups/new", s.authed(s.handleGroupForm))
	mux.HandleFunc("POST /web/groups/new", s.authed(s.handleGroupForm))
	mux.HandleFunc("GET /web/groups/{id}", s.authed(s.handleGroupForm))
	mux.HandleFunc("POST /web/groups/{id}", s.authed(s.handleGroupForm))
	mux.HandleFunc("POST /web/groups/new/preview", s.authed(s.handleGroupLivePreview))
	mux.HandleFunc("POST /web/groups/{id}/preview", s.authed(s.handleGroupLivePreview))
	mux.HandleFunc("GET /web/groups/{id}/delete", s.authed(s.handleDeleteGroup))
	mux.HandleFunc("POST /web/groups/{id}/delete", s.authed(s.handleDeleteGroup))
	mux.HandleFunc("GET /web/order", s.authed(s.handleOrder))
	mux.HandleFunc("POST /web/libraries/{id}/move", s.authed(s.handleMove("libraries")))
	mux.HandleFunc("POST /web/groups/{id}/move", s.authed(s.handleMove("groups")))
	mux.HandleFunc("GET /web/import", s.authed(s.importing(s.handleImportPage)))
	mux.HandleFunc("POST /web/import", s.authed(s.importing(s.handleImport)))
	mux.HandleFunc("POST /web/import/{id}/retry", s.authed(s.importing(s.handleRetryImport)))
	mux.HandleFunc("GET /web/import/{id}/delete", s.authed(s.importing(s.handleDeleteImport)))
	mux.HandleFunc("POST /web/import/{id}/delete", s.authed(s.importing(s.handleDeleteImport)))
	mux.HandleFunc("GET /web/login", s.handleLogin)
	mux.HandleFunc("GET /web/auth/callback", s.handleCallback)
	mux.HandleFunc("POST /web/logout", s.handleLogout)
	mux.HandleFunc("GET /web/static/style.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", staticCache)
		_, _ = w.Write(css)
	})
	mux.HandleFunc("GET /web/static/literata.woff2", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "font/woff2")
		w.Header().Set("Cache-Control", staticCache)
		_, _ = w.Write(literataWOFF2)
	})
	mux.HandleFunc("GET /web/static/htmx.min.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", staticCache)
		_, _ = w.Write(htmxJS)
	})
	mux.HandleFunc("GET /web/static/complete.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", staticCache)
		_, _ = w.Write(completeJS)
	})
	mux.HandleFunc("GET /web/static/timezone.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", staticCache)
		_, _ = w.Write(timezoneJS)
	})
	mux.HandleFunc("GET /web/static/favicon.svg", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", staticCache)
		_, _ = w.Write(faviconSVG)
	})
	mux.HandleFunc("/web/", func(w http.ResponseWriter, r *http.Request) { s.notFound(w, r, s.sessionUser(r)) }) // anything else under /web/
	protected := new(http.CrossOriginProtection).Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Add("Vary", "Accept-Language")
		w.Header().Set("Cache-Control", "no-store")
		protected.ServeHTTP(w, r)
	}), nil
}

// page is what the layout renders; each page's data embeds it.
type page struct {
	User        reading.UserID // the session's user; empty on pages shown without one
	Title, Text string
	LoginLink   bool
	Config      bool // a configuration page, for the navigation
	Import      bool // an import page, for the navigation; neither: a collections page
}

// locale returns the catalog that best fits r's Accept-Language.
func (s *server) locale(r *http.Request) *locale {
	return s.locales.match(r.Header.Get("Accept-Language"))
}

func (s *server) render(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	s.renderPart(w, r, status, name, "layout", data)
}

// renderPart renders the template part of page name: "layout" for the whole page.
func (s *server) renderPart(w http.ResponseWriter, r *http.Request, status int, name, part string, data any) {
	var buf bytes.Buffer
	l, zone := s.locale(r), s.zone(r)
	tmpl, err := s.pages[l][name].Clone()
	if err == nil {
		tmpl.Funcs(template.FuncMap{"date": func(t time.Time, unknown string) string { return date(l, zone, t, unknown) }})
		err = tmpl.ExecuteTemplate(&buf, part, data)
	}
	if err != nil {
		s.log.Error("render", "page", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// message shows a page with a title and a text, both already translated.
func (s *server) message(w http.ResponseWriter, r *http.Request, status int, title, text string, loginLink bool) {
	s.render(w, r, status, "message", page{Title: title, Text: text, LoginLink: loginLink})
}

// notFound shows the not-found page, with the navigation when user is set.
func (s *server) notFound(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	l := s.locale(r)
	s.render(w, r, http.StatusNotFound, "message", page{User: user, Title: l.t("error.not_found.title"), Text: l.t("error.not_found.text")})
}

// sessionUser returns the user of r's session, or "" without a valid one.
func (s *server) sessionUser(r *http.Request) reading.UserID {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	user, _ := s.manage.SessionUser(r.Context(), c.Value) // "" on any error
	return user
}

// zone returns the time zone timezone.js read from the browser, or Europe/Paris
// before the script ran or when the zone is unknown here.
func (s *server) zone(r *http.Request) *time.Location {
	c, err := r.Cookie(zoneCookie)
	if err != nil || c.Value == "" || c.Value == "Local" { // LoadLocation takes both, for UTC and the server's zone
		return s.paris
	}
	zone, err := time.LoadLocation(c.Value)
	if err != nil {
		s.log.Debug("unknown browser time zone", "zone", c.Value, "err", err)
		return s.paris
	}
	return zone
}

// date formats t in zone, or returns unknown for a zero time.
func date(l *locale, zone *time.Location, t time.Time, unknown string) string {
	if t.IsZero() {
		return unknown
	}
	return t.In(zone).Format(l.t("format.date"))
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.Error(what, "path", r.URL.Path, "err", err)
	s.render(w, r, http.StatusInternalServerError, "message", page{User: s.sessionUser(r), Title: s.locale(r).t("error.internal.title")})
}

// authed passes the session's user to h. Without a valid session, a GET is
// sent to the login (HEAD too), anything else and any htmx request answer 401.
func (s *server) authed(h func(w http.ResponseWriter, r *http.Request, user reading.UserID)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookie); err == nil {
			user, err := s.manage.SessionUser(r.Context(), c.Value)
			if err == nil {
				h(w, r, user)
				return
			}
			if !errors.Is(err, hub.ErrNotFound) {
				s.fail(w, r, "session lookup", err)
				return
			}
		}
		htmx := r.Header.Get("HX-Request") == "true"
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !htmx {
			http.Redirect(w, r, "/web/login", http.StatusSeeOther)
			return
		}
		if htmx { // swapped into a page: no second layout, and no redirect for the XHR to follow
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			l := s.locale(r)
			_, _ = io.WriteString(w, `<p>`+html.EscapeString(l.t("session.expired.title"))+` — <a href="/web/login">`+html.EscapeString(l.t("session.reconnect"))+`</a></p>`)
			return
		}
		l := s.locale(r)
		s.message(w, r, http.StatusUnauthorized, l.t("session.expired.title"), l.t("session.expired.text"), true)
	}
}

func (s *server) handleHome(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	libs, err := s.manage.Libraries(r.Context(), user)
	if err != nil {
		s.fail(w, r, "libraries", err)
		return
	}
	groups, err := s.manage.Groups(r.Context(), user)
	if err != nil {
		s.fail(w, r, "groups", err)
		return
	}
	views, lone := groupViews(groups, libs)
	s.render(w, r, http.StatusOK, "home", struct {
		page
		Libraries []hub.LibraryInfo // without a group
		Groups    []groupView
	}{page{User: user}, lone, views})
}

func (s *server) handleConfig(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	devs, err := s.manage.Devices(r.Context(), user)
	if err != nil {
		s.fail(w, r, "devices", err)
		return
	}
	sources, err := s.sources(r, user)
	if err != nil {
		s.fail(w, r, "sources", err)
		return
	}
	s.render(w, r, http.StatusOK, "config", struct {
		page
		sourcesData
		Devices  []hub.DeviceInfo
		Firmware *firmwareData // nil: no section
	}{page{User: user, Title: s.locale(r).t("config.title"), Config: true}, sources, devs, s.firmwareCard()})
}

func join(s []string) string { return strings.Join(s, ", ") }
