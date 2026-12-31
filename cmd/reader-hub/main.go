package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the NixOS unit has no guaranteed zoneinfo for the web UI's dates

	"github.com/Crocmagnon/reader-hub/internal/adapters/bookorbit"
	"github.com/Crocmagnon/reader-hub/internal/adapters/config"
	"github.com/Crocmagnon/reader-hub/internal/adapters/files"
	"github.com/Crocmagnon/reader-hub/internal/adapters/github"
	"github.com/Crocmagnon/reader-hub/internal/adapters/httpapi"
	"github.com/Crocmagnon/reader-hub/internal/adapters/libgourou"
	"github.com/Crocmagnon/reader-hub/internal/adapters/miniflux"
	"github.com/Crocmagnon/reader-hub/internal/adapters/readeck"
	"github.com/Crocmagnon/reader-hub/internal/adapters/sqlite"
	"github.com/Crocmagnon/reader-hub/internal/adapters/web"
	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const usage = `usage: reader-hub <command>

commands:
  serve        run the sync server
  poll         run one poll cycle per source and user, then exit
               --confirm-deletions  let a full comparison delete past
                                    the mass-deletion guard, for this run
  device-add   register a device and print its token
               --user <id> --name <name> --client <kobo|crosspoint>

The configuration file is read from $READER_HUB_CONFIG.
`

// sourceTimeout bounds each request to a source. A cycle has no overall
// deadline: the timer starts a oneshot, which never overlaps itself, and a first
// import of hundreds of bookmarks takes longer than the timer's period.
const sourceTimeout = 30 * time.Second

var log = slog.New(slog.NewTextHandler(os.Stderr, nil))

func main() {
	slog.SetDefault(log) // the domain logs through the default logger
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmds := map[string]func(config.Config, []string) error{"serve": serve, "poll": poll, "device-add": deviceAdd}
	cmd, ok := cmds[os.Args[1]]
	if !ok {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cfg, err := config.Load(os.Getenv("READER_HUB_CONFIG"))
	if err == nil {
		err = cmd(cfg, os.Args[2:])
	}
	if err != nil {
		log.Error(os.Args[1]+" failed", "err", err)
		os.Exit(1)
	}
}

// open opens the stores, upserts the configured users and seeds the libraries
// of users not seeded yet. It also returns the users whose libraries were
// already seeded but whose configuration still has some: those are ignored.
func open(ctx context.Context, cfg config.Config) (*sqlite.Store, *files.Store, []reading.UserID, error) {
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		return nil, nil, nil, err
	}
	store, err := sqlite.Open(filepath.Join(cfg.StateDir, "reader-hub.db"))
	if err != nil {
		return nil, nil, nil, err
	}
	var ignored []reading.UserID
	err = store.WithTx(ctx, func(tx *sqlite.Store) error {
		for _, u := range cfg.Users {
			if err := tx.PutUser(ctx, u.ID, ""); err != nil {
				return err
			}
			alreadySeeded, err := hub.Seed(ctx, tx, u.ID, u.Libraries, u.Sources())
			if err != nil {
				return fmt.Errorf("user %s: %w", u.ID, err)
			}
			if alreadySeeded && len(u.Libraries) > 0 {
				ignored = append(ignored, u.ID)
			}
		}
		return nil
	})
	if err != nil {
		_ = store.Close()
		return nil, nil, nil, fmt.Errorf("upsert users: %w", err)
	}
	return store, files.New(filepath.Join(cfg.StateDir, "files")), ignored, nil
}

// app is the wiring serve, poll, device-add and the end-to-end tests share.
type app struct {
	store            *sqlite.Store
	handler          http.Handler // the device API
	poller           *hub.Poller
	manage           *hub.ManageService
	fw               *firmware.Bridge // nil: no firmware updates
	users            []config.User
	ignoredLibraries []reading.UserID
	pollLock         string // the file each poll holds locked, so polls never overlap
}

func newApp(ctx context.Context, cfg config.Config) (*app, error) {
	store, fs, ignored, err := open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	sources := map[reading.UserID][]string{}
	logins := map[string]reading.UserID{}
	saver := readeckSaver{users: map[reading.UserID]config.Conn{}, hc: &http.Client{Timeout: 10 * time.Second}}
	for _, u := range cfg.Users {
		sources[u.ID] = u.Sources()
		if u.Readeck != nil {
			saver.users[u.ID] = *u.Readeck
		}
		if u.Login != "" {
			logins[u.Login] = u.ID
		}
	}
	manageTx := func(ctx context.Context, fn func(hub.ManageStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	syncTx := func(ctx context.Context, fn func(hub.SyncStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	pollTx := func(ctx context.Context, fn func(hub.PollerStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	var fw *firmware.Bridge
	if c := cfg.Firmware; c != nil {
		hc := githubClient()
		var services []*firmware.Service
		for _, s := range c.Sources {
			blobs := files.New(filepath.Join(c.CacheDir, string(s.Board)))
			services = append(services, firmware.NewService(s.Board, s.Source, github.New(c.APIURL, s.Repo, s.MaxSize, hc), blobs, time.Now, log))
		}
		fw = firmware.NewBridge(services...)
	}
	return &app{
		store:            store,
		handler:          httpapi.New(store, hub.NewSyncService(syncTx, fs, saver), fw, log),
		poller:           hub.NewPoller(pollTx, fs),
		manage:           hub.NewManageService(manageTx, sources, logins),
		fw:               fw,
		users:            cfg.Users,
		ignoredLibraries: ignored,
		pollLock:         filepath.Join(cfg.StateDir, "poll.lock"),
	}, nil
}

// githubClient bounds the wait for GitHub's answers; the release query and the
// download bound their whole duration themselves.
func githubClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: t}
}

func (a *app) Close() error { return a.store.Close() }

// rootHandler serves the device API, and the web UI under /web/ when web is
// not nil.
func (a *app) rootHandler(web http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", a.handler)
	if web != nil {
		mux.Handle("/web/", web)
		mux.Handle("/web", web)
		mux.Handle("GET /{$}", http.RedirectHandler("/web/", http.StatusSeeOther))
	}
	return mux
}

// webHandler builds the web UI from its configuration section; hc talks to the
// OIDC issuer.
func (a *app) webHandler(w config.Web, hc *http.Client, imp *importing.Service, polls *hub.ManualPolls) (http.Handler, error) {
	secret, err := os.ReadFile(w.ClientSecretFile)
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	clientSecret := strings.TrimSpace(string(secret))
	if clientSecret == "" {
		return nil, fmt.Errorf("web: %s is empty", w.ClientSecretFile)
	}
	return web.New(web.Config{
		URL: w.URL, DeviceURL: w.DeviceURL, Issuer: w.Issuer, ClientID: w.ClientID, ClientSecret: clientSecret,
		HTTPClient: hc,
	}, a.manage, imp, a.fw, polls, log)
}

// importer builds the Adobe import from cfg, or returns nil without an adobe section.
// The tools use a working copy of the activation in <state_dir>/adobe/, made from
// the configured files when missing: libgourou writes to activation.xml. To switch
// to another activation, delete <state_dir>/adobe/.
func importer(cfg config.Config) (*importing.Service, error) {
	if cfg.Adobe == nil {
		return nil, nil
	}
	dir := filepath.Join(cfg.StateDir, "adobe")
	warn, err := libgourou.Prepare(dir, cfg.Adobe.DeviceFile, cfg.Adobe.ActivationFile, cfg.Adobe.DeviceKeyFile)
	if err != nil {
		return nil, fmt.Errorf("adobe: %w", err)
	}
	if warn {
		log.Warn("the Adobe working copy differs from the configured files and wins; delete it to use them", "dir", dir)
	}
	shelf := bookorbitShelf{users: map[reading.UserID]config.Conn{}, hc: &http.Client{Timeout: 5 * time.Minute}}
	for _, u := range cfg.Users {
		if u.BookOrbit != nil {
			shelf.users[u.ID] = *u.BookOrbit
		}
	}
	return importing.NewService(libgourou.Tools{Dir: dir}, shelf, files.NewImports(filepath.Join(cfg.StateDir, "imports"))), nil
}

// bookorbitShelf uploads books to each user's BookOrbit; it implements importing.Shelf.
type bookorbitShelf struct {
	users map[reading.UserID]config.Conn
	hc    *http.Client // long timeout: uploads of large books
}

func (s bookorbitShelf) client(user reading.UserID) (*bookorbit.Client, error) {
	b, ok := s.users[user]
	if !ok {
		return nil, hub.ErrNotConfigured
	}
	token, err := readToken(b.TokenFile)
	if err != nil {
		return nil, err
	}
	return bookorbit.New(b.URL, token, s.hc), nil
}

func (s bookorbitShelf) Libraries(ctx context.Context, user reading.UserID) ([]importing.Library, error) {
	c, err := s.client(user)
	if err != nil {
		return nil, err
	}
	return c.Libraries(ctx)
}

func (s bookorbitShelf) Upload(ctx context.Context, user reading.UserID, lib importing.LibraryID, name, path string) error {
	c, err := s.client(user)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return c.Upload(ctx, lib, name, f)
}

// warnIgnoredLibraries is logged by serve only.
func (a *app) warnIgnoredLibraries() {
	for _, u := range a.ignoredLibraries {
		log.Warn("libraries in the configuration are ignored: managed in the web UI", "user", u)
	}
}

// pollOnce runs, for each user, one poll cycle per configured source through
// hc. One user failing does not skip the others.
func (a *app) pollOnce(ctx context.Context, hc *http.Client) error {
	unlock, err := files.Lock(ctx, a.pollLock)
	if err != nil {
		return fmt.Errorf("poll lock: %w", err)
	}
	defer func() { _ = unlock() }()
	var errs []error
	for _, u := range a.users {
		errs = append(errs, a.pollUser(ctx, hc, u))
	}
	return errors.Join(errs...)
}

// manualPoll returns the poll of one user's sources that the web UI starts.
func (a *app) manualPoll(hc *http.Client) hub.PollFunc {
	return func(ctx context.Context, user reading.UserID) error {
		unlock, err := files.Lock(ctx, a.pollLock)
		if err != nil {
			return fmt.Errorf("poll lock: %w", err)
		}
		defer func() { _ = unlock() }()
		for _, u := range a.users {
			if u.ID == user {
				return a.pollUser(ctx, hc, u)
			}
		}
		return fmt.Errorf("user %s is not in the configuration", user)
	}
}

// pollUser runs one poll cycle per source of u through hc: Readeck, Miniflux,
// then BookOrbit. One source failing does not skip the others. The caller
// holds the poll lock.
func (a *app) pollUser(ctx context.Context, hc *http.Client, u config.User) error {
	var errs []error
	if r := u.Readeck; r != nil {
		errs = append(errs, a.cycle(ctx, u.ID, readeck.Name, r.TokenFile, func(token string) hub.Source {
			return readeck.New(r.URL, token, hc)
		}))
	}
	if m := u.Miniflux; m != nil {
		errs = append(errs, a.cycle(ctx, u.ID, miniflux.Name, m.TokenFile, func(token string) hub.Source {
			return miniflux.New(m.URL, m.PublicURL, token, hc)
		}))
	}
	if b := u.BookOrbit; b != nil {
		// A Client keeps its listing unlocked: it is built here, for this one cycle.
		errs = append(errs, a.cycle(ctx, u.ID, bookorbit.Name, b.TokenFile, func(token string) hub.Source {
			return bookorbit.New(b.URL, token, hc)
		}))
	}
	return errors.Join(errs...)
}

func readToken(file string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return "", fmt.Errorf("%s is empty", file)
	}
	return token, nil
}

// cycle reads the token file and runs one cycle on the source built with it;
// name is the source's, recorded when the token cannot be read.
func (a *app) cycle(ctx context.Context, user reading.UserID, name, tokenFile string, src func(token string) hub.Source) error {
	token, err := readToken(tokenFile)
	if err != nil {
		return fmt.Errorf("user %s: %s: %w", user, name, a.poller.Fail(ctx, user, name, fmt.Errorf("token: %w", err)))
	}
	s := src(token)
	if err := a.poller.Cycle(ctx, user, s); err != nil {
		return fmt.Errorf("user %s: %s: %w", user, s.Name(), err)
	}
	return nil
}

// readeckSaver saves links to each user's Readeck; it implements hub.URLSaver.
type readeckSaver struct {
	users map[reading.UserID]config.Conn
	hc    *http.Client
}

func (s readeckSaver) SaveURL(ctx context.Context, user reading.UserID, url string) error {
	r, ok := s.users[user]
	if !ok {
		return hub.ErrNotConfigured
	}
	token, err := readToken(r.TokenFile)
	if err != nil {
		return err
	}
	return readeck.New(r.URL, token, s.hc).SaveURL(ctx, url)
}

func serve(cfg config.Config, _ []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	a, err := newApp(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	a.warnIgnoredLibraries()
	var webHandler http.Handler
	if cfg.Web != nil {
		imp, err := importer(cfg)
		if err != nil {
			return err
		}
		// Deferred calls run last first: polls are cancelled, then awaited,
		// then the store closes.
		pollCtx, cancelPolls := context.WithCancel(ctx)
		polls := hub.NewManualPolls(pollCtx, a.manualPoll(&http.Client{Timeout: sourceTimeout}), log)
		defer polls.Wait()
		defer cancelPolls()
		if webHandler, err = a.webHandler(*cfg.Web, &http.Client{Timeout: 10 * time.Second}, imp, polls); err != nil {
			return err
		}
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           a.rootHandler(webHandler),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", cfg.Listen)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutCtx)
}

func poll(cfg config.Config, args []string) error {
	fl := flag.NewFlagSet("poll", flag.ContinueOnError)
	confirm := fl.Bool("confirm-deletions", false, "let a full comparison delete past the mass-deletion guard")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() > 0 {
		return fmt.Errorf("poll: unexpected arguments %q; usage: reader-hub poll [--confirm-deletions]", fl.Args())
	}
	ctx := context.Background()
	a, err := newApp(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	a.poller.ConfirmDeletions = *confirm
	return a.pollOnce(ctx, &http.Client{Timeout: sourceTimeout})
}

func deviceAdd(cfg config.Config, args []string) error {
	fl := flag.NewFlagSet("device-add", flag.ContinueOnError)
	user := fl.String("user", "", "user ID from the configuration")
	name := fl.String("name", "", "device name")
	client := fl.String("client", "", "kobo or crosspoint")
	if err := fl.Parse(args); err != nil {
		return err
	}
	clientType, err := hub.ParseClientType(*client)
	if *name == "" || err != nil {
		return errors.New("device-add needs --name and --client kobo|crosspoint")
	}
	known := false
	for _, u := range cfg.Users {
		known = known || u.ID == reading.UserID(*user)
	}
	if !known {
		return fmt.Errorf("user %q is not in the configuration", *user)
	}
	ctx := context.Background()
	a, err := newApp(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	token, device, err := a.manage.AddDevice(ctx, reading.UserID(*user), *name, clientType)
	if err != nil {
		return err
	}
	log.Info("device added", "user", *user, "device", device, "name", *name)
	fmt.Println(token) // shown once: only its hash is stored
	return nil
}
