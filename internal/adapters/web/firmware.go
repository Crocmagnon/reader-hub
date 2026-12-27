package web

import (
	"net/http"

	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// firmwareData is what the firmware card of the configuration page renders.
type firmwareData struct {
	Boards     []firmware.Status
	Refreshing bool
	Busy       bool // refreshing or downloading: the card reloads itself
}

// firmwareCard returns nil without firmware updates.
func (s *server) firmwareCard() *firmwareData {
	if s.fw == nil {
		return nil
	}
	d := &firmwareData{Boards: s.fw.Statuses()}
	for _, b := range d.Boards {
		d.Refreshing = d.Refreshing || b.Refreshing
		d.Busy = d.Busy || b.Refreshing || b.Downloading
	}
	return d
}

// withFirmware answers not found to users of a server without firmware updates.
func (s *server) withFirmware(h func(http.ResponseWriter, *http.Request, reading.UserID)) func(http.ResponseWriter, *http.Request, reading.UserID) {
	return func(w http.ResponseWriter, r *http.Request, user reading.UserID) {
		if s.fw == nil {
			s.notFound(w, r, user)
			return
		}
		h(w, r, user)
	}
}

// handleFirmwareRefresh starts a refresh of the offered firmware. It answers
// htmx with the firmware card, and a plain form with the page.
func (s *server) handleFirmwareRefresh(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	s.log.Info("firmware refresh asked", "user", user, "trigger", "web")
	s.fw.Refresh(r.Context())
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, "/web/config", http.StatusSeeOther)
		return
	}
	s.handleFirmware(w, r, user)
}

// handleFirmware answers the firmware card, which htmx reloads while it is busy.
func (s *server) handleFirmware(w http.ResponseWriter, r *http.Request, _ reading.UserID) {
	s.renderPart(w, r, http.StatusOK, "config", "firmware", s.firmwareCard())
}
