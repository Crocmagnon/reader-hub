package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// newFakeGitHub serves one release of the fork, its assets behind a redirect as
// GitHub's browser_download_url are.
func newFakeGitHub(t *testing.T, image []byte) *httptest.Server {
	t.Helper()
	const bin = "reader-xteink-2099.1.1-x4pro.bin"
	h := sha256.Sum256(image)
	assets := map[string][]byte{bin: image, "SHA256SUMS": fmt.Appendf(nil, "%x  %s\n", h, bin)}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("GET /repos/Crocmagnon/reader-xteink/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		var list []map[string]any
		for name, b := range assets {
			list = append(list, map[string]any{"name": name, "size": len(b), "browser_download_url": srv.URL + "/download/" + name})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "xteink-2099.1.1", "assets": list})
	})
	mux.HandleFunc("GET /download/{name}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/objects/"+r.PathValue("name"), http.StatusFound)
	})
	mux.HandleFunc("GET /objects/{name}", func(w http.ResponseWriter, r *http.Request) {
		b, ok := assets[r.PathValue("name")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	})
	return srv
}

func TestE2E_Firmware(t *testing.T) {
	image := []byte("\xe9 fake x4pro firmware image")
	gh := newFakeGitHub(t, image)
	e := newEnvOpts(t, envOpts{web: true, firmwareAPI: gh.URL})

	// The first check starts the download and is told to come back.
	status, raw := e.x4.get("/api/v1/firmware/latest?board=x4pro")
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if status != http.StatusServiceUnavailable {
			break
		}
		time.Sleep(10 * time.Millisecond)
		status, raw = e.x4.get("/api/v1/firmware/latest?board=x4pro")
	}
	if status != http.StatusOK {
		t.Fatalf("check: status %d: %s", status, raw)
	}
	var offer struct {
		Version, Board, SHA256 string
		Size                   int
	}
	if err := json.Unmarshal(raw, &offer); err != nil {
		t.Fatal(err)
	}
	if offer.Version != "2099.1.1" || offer.Board != "x4pro" || offer.Size != len(image) {
		t.Fatalf("offer = %+v", offer)
	}
	status, body := e.x4.get("/api/v1/firmware/" + offer.SHA256)
	h := sha256.Sum256(body)
	if status != http.StatusOK || hex.EncodeToString(h[:]) != offer.SHA256 {
		t.Fatalf("download: status %d, sha256 %x, want the offer's %s", status, h, offer.SHA256)
	}

	// The web UI shows what the devices are offered.
	if p := e.browser().get("/web/config"); !strings.Contains(p.body, "version 2099.1.1") {
		t.Errorf("no offered version on the configuration page:\n%s", p.body)
	}
}
