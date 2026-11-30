// Package web is the browser UI under /web/: OIDC login, devices and collections.
package web

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

var (
	//go:embed templates/*.html
	templateFS embed.FS
	//go:embed static/style.css
	styleCSS []byte
)

const csp = "default-src 'self'; frame-ancestors 'none'; form-action 'self'"

// Config is the UI's configuration. URL and DeviceURL are https origins;
// HTTPClient talks to the issuer (nil: a client with a 10 s timeout).
type Config struct {
	URL, DeviceURL, Issuer, ClientID, ClientSecret string
	HTTPClient                                     *http.Client
}

type server struct {
	cfg    Config
	manage *hub.ManageService
	log    *slog.Logger
	pages  map[string]*template.Template

	mu   sync.Mutex
	prov *oidc.Provider // built on the first successful discovery
}

// New returns the handler of /web and /web/….
func New(cfg Config, manage *hub.ManageService, log *slog.Logger) http.Handler {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	s := &server{cfg: cfg, manage: manage, log: log, pages: map[string]*template.Template{}}
	for _, name := range []string{"home", "message"} {
		s.pages[name] = template.Must(template.ParseFS(templateFS, "templates/layout.html", "templates/"+name+".html"))
	}
	mux := http.NewServeMux()
	mux.Handle("GET /web", http.RedirectHandler("/web/", http.StatusSeeOther))
	mux.HandleFunc("GET /web/{$}", s.authed(s.handleHome))
	mux.HandleFunc("GET /web/login", s.handleLogin)
	mux.HandleFunc("GET /web/auth/callback", s.handleCallback)
	mux.HandleFunc("POST /web/logout", s.handleLogout)
	mux.HandleFunc("GET /web/static/style.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(styleCSS)
	})
	protected := new(http.CrossOriginProtection).Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("Cache-Control", "no-store")
		protected.ServeHTTP(w, r)
	})
}

// page is what the templates render.
type page struct {
	User        reading.UserID // the session's user; empty on pages shown without one
	Title, Text string
	LoginLink   bool
}

func (s *server) render(w http.ResponseWriter, status int, name string, data page) {
	var buf bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&buf, "layout", data); err != nil {
		s.log.Error("render", "page", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *server) message(w http.ResponseWriter, status int, title, text string, loginLink bool) {
	s.render(w, status, "message", page{Title: title, Text: text, LoginLink: loginLink})
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.Error(what, "path", r.URL.Path, "err", err)
	s.message(w, http.StatusInternalServerError, "Erreur interne", "", false)
}

// authed passes the session's user to h. Without a valid session, a GET is
// sent to the login (HEAD too), anything else answers 401.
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
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, "/web/login", http.StatusSeeOther)
			return
		}
		s.message(w, http.StatusUnauthorized, "Session expirée", "Rien n'a été modifié.", true)
	}
}

func (s *server) handleHome(w http.ResponseWriter, _ *http.Request, user reading.UserID) {
	s.render(w, http.StatusOK, "home", page{User: user})
}
