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
	"github.com/Crocmagnon/reader-hub/internal/adapters/readeck"
	"github.com/Crocmagnon/reader-hub/internal/adapters/sqlite"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const usage = `usage: reader-hub <command>

commands:
  serve        run the sync server
  poll         run one poll cycle per user, then exit
  device-add   register a device and print its token
               --user <id> --name <name> --client <kobo|crosspoint>

The configuration file is read from $READER_HUB_CONFIG.
`

const (
	readeckTimeout = 30 * time.Second
	cycleTimeout   = 50 * time.Second // the poll timer fires every minute
)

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

func serve(cfg config.Config, _ []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	store, fs, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	tx := func(ctx context.Context, fn func(hub.SyncStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           httpapi.New(store, hub.NewSyncService(tx, fs), log),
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

func poll(cfg config.Config, _ []string) error {
	ctx := context.Background()
	store, fs, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	tx := func(ctx context.Context, fn func(hub.PollerStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	poller := hub.NewPoller(tx, fs)
	hc := &http.Client{Timeout: readeckTimeout}
	var errs []error
	for _, u := range cfg.Users {
		if u.Readeck == nil {
			continue
		}
		if err := cycle(ctx, poller, hc, u); err != nil {
			errs = append(errs, fmt.Errorf("user %s: %w", u.ID, err))
		}
	}
	return errors.Join(errs...)
}

func cycle(ctx context.Context, poller *hub.Poller, hc *http.Client, u config.User) error {
	token, err := os.ReadFile(u.Readeck.TokenFile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, cycleTimeout)
	defer cancel()
	return poller.Cycle(ctx, u.ID, readeck.New(u.Readeck.URL, strings.TrimSpace(string(token)), hc))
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
	secret := make([]byte, 32)
	_, _ = rand.Read(secret) // never fails
	token := base64.RawURLEncoding.EncodeToString(secret)
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	device := reading.DeviceID(hex.EncodeToString(id))
	if err := store.PutDevice(ctx, reading.UserID(*user), device, *name, *client, hub.TokenHash(token)); err != nil {
		return err
	}
	log.Info("device added", "user", *user, "device", device, "name", *name)
	fmt.Println(token) // shown once: only its hash is stored
	return nil
}
