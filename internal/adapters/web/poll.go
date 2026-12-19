package web

import (
	"net/http"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// sourcesData is what the sources card of the configuration page renders.
type sourcesData struct {
	Sources []hub.PollStatus
	Poll    hub.PollRun // the user's latest manual poll
}

func (s *server) sources(r *http.Request, user reading.UserID) (sourcesData, error) {
	sources, err := s.manage.SourceStatuses(r.Context(), user)
	return sourcesData{Sources: sources, Poll: s.polls.Last(user)}, err
}

// handlePoll starts a poll of the user's sources, unless one runs already. It
// answers htmx with the sources card, and a plain form with the page.
func (s *server) handlePoll(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	s.polls.Start(user)
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, "/web/config", http.StatusSeeOther)
		return
	}
	s.handlePollState(w, r, user)
}

// handlePollState answers the sources card, which htmx reloads while a poll runs.
func (s *server) handlePollState(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	data, err := s.sources(r, user)
	if err != nil {
		s.fail(w, r, "sources", err)
		return
	}
	s.renderPart(w, r, http.StatusOK, "config", "sources", data)
}
