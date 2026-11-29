package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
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

	"github.com/Crocmagnon/reader-hub/internal/adapters/config"
	"github.com/Crocmagnon/reader-hub/internal/adapters/files"
	"github.com/Crocmagnon/reader-hub/internal/adapters/httpapi"
	"github.com/Crocmagnon/reader-hub/internal/adapters/miniflux"
	"github.com/Crocmagnon/reader-hub/internal/adapters/readeck"
	"github.com/Crocmagnon/reader-hub/internal/adapters/sqlite"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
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

// open opens the stores and upserts the configured users and their libraries.
func open(ctx context.Context, cfg config.Config) (*sqlite.Store, *files.Store, error) {
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		return nil, nil, err
	}
	store, err := sqlite.Open(filepath.Join(cfg.StateDir, "reader-hub.db"))
	if err != nil {
		return nil, nil, err
	}
	err = store.WithTx(ctx, func(tx *sqlite.Store) error {
		for _, u := range cfg.Users {
			if err := tx.PutUser(ctx, u.ID, ""); err != nil {
				return err
			}
			if err := hub.ValidateLibraries(u.Libraries, u.Sources()); err != nil {
				return fmt.Errorf("user %s: %w", u.ID, err)
			}
			if err := tx.PutLibraries(ctx, u.ID, u.Libraries); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = store.Close()
		return nil, nil, fmt.Errorf("upsert users: %w", err)
	}
	return store, files.New(filepath.Join(cfg.StateDir, "files")), nil
}

// app is the wiring serve, poll and the end-to-end tests share.
type app struct {
	store   *sqlite.Store
	handler http.Handler // the device API
	poller  *hub.Poller
	users   []config.User
}

func newApp(ctx context.Context, cfg config.Config) (*app, error) {
	store, fs, err := open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	syncTx := func(ctx context.Context, fn func(hub.SyncStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	pollTx := func(ctx context.Context, fn func(hub.PollerStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	return &app{
		store:   store,
		handler: httpapi.New(store, hub.NewSyncService(syncTx, fs), log),
		poller:  hub.NewPoller(pollTx, fs),
		users:   cfg.Users,
	}, nil
}

func (a *app) Close() error { return a.store.Close() }

// pollOnce runs, for each user, one poll cycle per configured source through
// hc: Readeck first, then Miniflux. One source failing does not skip the other.
func (a *app) pollOnce(ctx context.Context, hc *http.Client) error {
	var errs []error
	for _, u := range a.users {
		if r := u.Readeck; r != nil {
			errs = append(errs, a.cycle(ctx, u.ID, r.TokenFile, func(token string) hub.Source {
				return readeck.New(r.URL, token, hc)
			}))
		}
		if m := u.Miniflux; m != nil {
			errs = append(errs, a.cycle(ctx, u.ID, m.TokenFile, func(token string) hub.Source {
				return miniflux.New(m.URL, m.PublicURL, token, hc)
			}))
		}
	}
	return errors.Join(errs...)
}

// cycle reads the token file and runs one cycle on the source built with it.
func (a *app) cycle(ctx context.Context, user reading.UserID, tokenFile string, src func(token string) hub.Source) error {
	token, err := os.ReadFile(tokenFile)
	if err != nil {
		return fmt.Errorf("user %s: %w", user, err)
	}
	s := src(strings.TrimSpace(string(token)))
	if err := a.poller.Cycle(ctx, user, s); err != nil {
		return fmt.Errorf("user %s: %s: %w", user, s.Name(), err)
	}
	return nil
}

func serve(cfg config.Config, _ []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	a, err := newApp(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           a.handler,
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
	if *name == "" || (*client != "kobo" && *client != "crosspoint") {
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
	store, _, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	token, device, err := addDevice(ctx, store, reading.UserID(*user), *name, *client)
	if err != nil {
		return err
	}
	log.Info("device added", "user", *user, "device", device, "name", *name)
	fmt.Println(token) // shown once: only its hash is stored
	return nil
}

// addDevice registers a device and returns its token: only its hash is stored.
func addDevice(ctx context.Context, store *sqlite.Store, user reading.UserID, name, client string) (string, reading.DeviceID, error) {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret) // never fails
	token := base64.RawURLEncoding.EncodeToString(secret)
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	device := reading.DeviceID(hex.EncodeToString(id))
	return token, device, store.PutDevice(ctx, user, device, name, hub.ClientType(client), hub.TokenHash(token), time.Now())
}
