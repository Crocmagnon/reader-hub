package web_test

import (
	"net/http"
	"strings"
	"testing"
)

func langHarness(t *testing.T, lang string) *harness {
	t.Helper()
	h := newHarness(t)
	h.login()
	h.lang = lang
	return h
}

func TestLang_DefaultEnglish(t *testing.T) {
	r := langHarness(t, "").get("/web/config")
	for _, want := range []string{`<html lang="en">`, "Log out"} {
		if !strings.Contains(r.body, want) {
			t.Errorf("body lacks %q:\n%s", want, r.body)
		}
	}
	if vary := strings.Join(r.Header.Values("Vary"), ","); !strings.Contains(vary, "Accept-Language") {
		t.Errorf("Vary = %q; want Accept-Language", vary)
	}
}

func TestLang_French(t *testing.T) {
	r := langHarness(t, "fr-FR,fr;q=0.9").get("/web/config")
	for _, want := range []string{`<html lang="fr">`, "Se déconnecter"} {
		if !strings.Contains(r.body, want) {
			t.Errorf("body lacks %q:\n%s", want, r.body)
		}
	}
}

func TestLang_Unsupported(t *testing.T) {
	r := langHarness(t, "de").get("/web/config")
	if !strings.Contains(r.body, `<html lang="en">`) {
		t.Errorf("want English for an unsupported language:\n%s", r.body)
	}
}

func TestLang_ExpiredSessionFragment(t *testing.T) {
	h := newHarness(t)
	for lang, want := range map[string]string{"en": "Session expired", "fr": "Session expirée"} {
		req, err := http.NewRequest(http.MethodPost, h.ui.URL+"/web/poll", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("HX-Request", "true")
		req.Header.Set("Accept-Language", lang)
		r := h.send(req)
		if r.StatusCode != http.StatusUnauthorized || !strings.Contains(r.body, want) {
			t.Errorf("%s: %d %q; want 401 with %q", lang, r.StatusCode, r.body, want)
		}
	}
}

func TestLang_NotFound(t *testing.T) {
	r := langHarness(t, "en").get("/web/nope")
	if r.StatusCode != http.StatusNotFound || !strings.Contains(r.body, "Not found") {
		t.Errorf("%d %q; want 404 Not found", r.StatusCode, r.body)
	}
}

func TestLang_UnusableAcceptLanguage(t *testing.T) {
	h := langHarness(t, "")
	for _, header := range []string{"*", ";;;"} {
		r := h.send(newGet(t, h.ui.URL+"/web/config", header))
		wantStatus(t, r, http.StatusOK)
		wantBody(t, r, `<html lang="en">`)
		if logs := h.logs.String(); strings.Contains(logs, "level=ERROR") || strings.Contains(logs, "level=WARN") {
			t.Errorf("Accept-Language %q logged:\n%s", header, logs)
		}
	}
}

func newGet(t *testing.T, target, acceptLanguage string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Language", acceptLanguage)
	return req
}
