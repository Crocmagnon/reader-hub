// Package httpapi is the HTTP API the devices sync through.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const maxBody = 1 << 20

type server struct {
	devices hub.Devices
	sync    *hub.SyncService
	log     *slog.Logger
}

// New returns the API handler. devices resolves the Bearer device tokens.
func New(devices hub.Devices, sync *hub.SyncService, log *slog.Logger) http.Handler {
	s := &server{devices: devices, sync: sync, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	mux.HandleFunc("POST /api/v1/sync", s.auth(s.handleSync))
	mux.HandleFunc("GET /api/v1/files/{version}", s.auth(s.handleFile))
	return mux
}

type authed func(w http.ResponseWriter, r *http.Request, user reading.UserID, device reading.DeviceID)

// auth resolves the Bearer token to its device, or answers 401.
func (s *server) auth(next authed) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			http.Error(w, "missing device token", http.StatusUnauthorized)
			return
		}
		user, device, err := s.devices.DeviceUser(r.Context(), hub.TokenHash(token))
		if errors.Is(err, hub.ErrNotFound) {
			http.Error(w, "unknown device token", http.StatusUnauthorized)
			return
		}
		if err != nil {
			s.fail(w, r, "device lookup", err)
			return
		}
		next(w, r, user, device)
	}
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.Error(what, "path", r.URL.Path, "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// handleSync reads the whole request before applying anything: a truncated or
// oversized body changes nothing.
func (s *server) handleSync(w http.ResponseWriter, r *http.Request, user reading.UserID, device reading.DeviceID) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "read request: "+err.Error(), http.StatusBadRequest)
		return
	}
	var req syncRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	skipped := 0
	for _, u := range req.Updates {
		if u.ID == "" {
			skipped++
		}
	}
	if skipped > 0 { // the domain skips them: a client bug worth seeing
		s.log.Warn("updates without ID skipped", "device", device, "count", skipped)
	}
	m, err := s.sync.Sync(r.Context(), user, device, req.domain())
	if err != nil {
		s.fail(w, r, "sync", err)
		return
	}
	body, err := json.Marshal(toManifest(m))
	if err != nil {
		s.fail(w, r, "encode manifest", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s *server) handleFile(w http.ResponseWriter, r *http.Request, user reading.UserID, _ reading.DeviceID) {
	v := r.PathValue("version")
	f, err := s.sync.File(r.Context(), user, reading.FileVersion(v))
	if errors.Is(err, hub.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, "open file", err)
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("ETag", `"`+v+`"`) // the version is the content's hash
	w.Header().Set("Content-Type", "application/epub+zip")
	http.ServeContent(w, r, "", time.Time{}, f)
}
