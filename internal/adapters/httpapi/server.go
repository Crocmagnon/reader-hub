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

	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const maxBody = 1 << 20

type server struct {
	devices  hub.Devices
	sync     *hub.SyncService
	firmware *firmware.Service // nil: no firmware updates, the endpoints answer 404
	log      *slog.Logger
}

// New returns the API handler. devices resolves the Bearer device tokens; fw
// nil turns the firmware endpoints off.
func New(devices hub.Devices, sync *hub.SyncService, fw *firmware.Service, log *slog.Logger) http.Handler {
	s := &server{devices: devices, sync: sync, firmware: fw, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	mux.HandleFunc("POST /api/v1/sync", s.auth(s.handleSync))
	mux.HandleFunc("GET /api/v1/files/{version}", s.auth(s.handleFile))
	mux.HandleFunc("GET /api/v1/firmware/latest", s.auth(s.handleFirmwareLatest))
	mux.HandleFunc("GET /api/v1/firmware/{sha256}", s.auth(s.handleFirmwareFile))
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

type firmwareOffer struct {
	Version string `json:"version"`
	Board   string `json:"board"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

func (s *server) handleFirmwareLatest(w http.ResponseWriter, r *http.Request, _ reading.UserID, device reading.DeviceID) {
	board := r.URL.Query().Get("board")
	s.log.Info("firmware check", "device", device, "user_agent", r.UserAgent(), "board", board)
	if s.firmware == nil {
		http.NotFound(w, r)
		return
	}
	b, err := firmware.ParseBoard(board)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	o, err := s.firmware.Latest(r.Context(), b)
	if err != nil {
		s.firmwareError(w, r, "firmware check", err)
		return
	}
	body, err := json.Marshal(firmwareOffer{Version: string(o.Version), Board: string(o.Board), Size: o.Size, SHA256: string(o.SHA256)})
	if err != nil {
		s.fail(w, r, "encode firmware offer", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

func (s *server) handleFirmwareFile(w http.ResponseWriter, r *http.Request, _ reading.UserID, device reading.DeviceID) {
	v := r.PathValue("sha256")
	s.log.Info("firmware download", "device", device, "user_agent", r.UserAgent(), "sha256", v, "range", r.Header.Get("Range"))
	if s.firmware == nil {
		http.NotFound(w, r)
		return
	}
	f, err := s.firmware.Open(r.Context(), reading.FileVersion(v))
	if err != nil {
		s.firmwareError(w, r, "open firmware", err)
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("ETag", `"`+v+`"`) // content-addressed
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// firmwareError answers 404 when there is no firmware to give (checked first:
// a release that GitHub reports missing is both), 502 when GitHub failed, 500
// otherwise.
func (s *server) firmwareError(w http.ResponseWriter, r *http.Request, what string, err error) {
	switch {
	case errors.Is(err, firmware.ErrNoFirmware):
		s.log.Info(what, "err", err)
		http.NotFound(w, r)
	case errors.Is(err, firmware.ErrUpstream):
		s.log.Warn(what, "err", err)
		http.Error(w, "firmware upstream unavailable", http.StatusBadGateway)
	default:
		s.fail(w, r, what, err)
	}
}
