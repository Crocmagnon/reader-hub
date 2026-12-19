package web_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

const refresh = `hx-trigger="every 2s"`

func TestWeb_PollButtonRunsAPollAndShowsItsProgress(t *testing.T) {
	h := loggedIn(t)
	page := h.get("/web/config")
	wantBody(t, page, `action="/web/poll"`, `hx-post="/web/poll"`, "Interroger maintenant", `<script src="/web/static/htmx.min.js?v=`)
	if strings.Contains(page.body, refresh) || strings.Contains(page.body, "Interrogation") {
		t.Errorf("a poll state before any poll:\n%s", page.body)
	}

	wantRedirect(t, h.post("/web/poll", nil), http.StatusSeeOther, "/web/config")
	if got := <-h.polled; got != "alice" {
		t.Fatalf("polled %q, want the session's user", got)
	}
	running := h.get("/web/config")
	wantBody(t, running, "Interrogation manuelle en cours", refresh, `hx-get="/web/poll"`)
	if !strings.Contains(running.body, "Interroger maintenant</button>") || !strings.Contains(running.body, "disabled") {
		t.Errorf("the button is not disabled while polling:\n%s", running.body)
	}

	h.pollDone <- nil
	h.polls.Wait()
	done := h.get("/web/poll")
	wantStatus(t, done, http.StatusOK)
	// Reloaded now and then, so the state goes once forgotten.
	wantBody(t, done, "Interrogation manuelle terminée le ", `<span class="name">src</span>`, `hx-trigger="every 60s"`)
	if strings.Contains(done.body, refresh) || strings.Contains(done.body, "<html") {
		t.Errorf("not the final fragment:\n%s", done.body)
	}
}

func TestWeb_PollButtonWithHtmxAnswersTheFragment(t *testing.T) {
	h := loggedIn(t)
	r := h.post("/web/poll", nil, "HX-Request", "true")
	<-h.polled
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, `id="sources"`, "Interrogation manuelle en cours", refresh)
	if strings.Contains(r.body, "<html") {
		t.Errorf("a whole page, want the fragment:\n%s", r.body)
	}
	// htmx parses fragments without scripting: a <noscript> refresh in one
	// becomes a live one and reloads the page.
	if strings.Contains(r.body, `http-equiv="refresh"`) {
		t.Errorf("the fragment carries the no-JS refresh:\n%s", r.body)
	}
	wantBody(t, h.get("/web/config"), `<noscript><meta http-equiv="refresh" content="3"></noscript>`)
	// A second click while it runs starts nothing.
	wantBody(t, h.post("/web/poll", nil, "HX-Request", "true"), "Interrogation manuelle en cours")
	h.pollDone <- nil
	h.polls.Wait()
	if len(h.polled) != 0 {
		t.Errorf("a second click started another poll")
	}
}

func TestWeb_PollFailureIsShown(t *testing.T) {
	h := loggedIn(t)
	h.post("/web/poll", nil)
	<-h.polled
	h.pollDone <- errors.New("user alice: readeck: <boom>")
	h.polls.Wait()
	r := h.get("/web/poll")
	wantBody(t, r, "Échec de l&#39;interrogation manuelle", `role="status"`, "user alice: readeck: &lt;boom&gt;")
}

func TestWeb_PollRefreshWithAnExpiredSessionStops(t *testing.T) {
	h := newHarness(t)
	req, err := http.NewRequest(http.MethodGet, h.ui.URL+"/web/poll", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("HX-Request", "true")
	r := h.send(req)
	wantStatus(t, r, http.StatusUnauthorized)
	wantBody(t, r, "Session expirée")
}

func TestWeb_PollNeedsASession(t *testing.T) {
	h := newHarness(t)
	wantStatus(t, h.post("/web/poll", nil), http.StatusUnauthorized)
	wantRedirect(t, h.get("/web/poll"), http.StatusSeeOther, "/web/login")
	if len(h.polled) != 0 {
		t.Errorf("a poll ran without a session")
	}
}
