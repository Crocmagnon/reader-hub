package main

// End-to-end scenarios: real JSON through the real HTTP handler, real SQLite and
// file store, the real poller and Readeck client against a fake Readeck.

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/adapters/config"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const e2eUser = "gabriel"

type env struct {
	t        *testing.T
	app      *app
	hc       *http.Client // for the fake sources
	dc       *http.Client // for the device API
	rd       *fakeReadeck
	mf       *fakeMiniflux
	bo       *fakeBookOrbit
	stateDir string
	api      *httptest.Server
	kobo, x4 *device
	issuer   *fakeIssuer      // web environments only
	polls    *hub.ManualPolls // web environments only
	claireRd *fakeReadeck     // claire's Readeck, with envOpts.claire
}

func newEnv(t *testing.T) *env { t.Helper(); return newEnvWith(t, true) }

// newEnvWith builds the environment; without withAllSources, the user's
// configuration has Readeck only, as in production before Miniflux and BookOrbit.
func newEnvWith(t *testing.T, withAllSources bool) *env {
	t.Helper()
	return newEnvOpts(t, envOpts{miniflux: withAllSources, bookorbit: withAllSources})
}

type envOpts struct {
	miniflux bool
	// bookorbit configures the fake BookOrbit, with the collections livres
	// (unread books by title) and sf (books tagged sf).
	bookorbit bool
	// web gives the user a login and serves the web UI, behind a fake OIDC
	// issuer, next to the device API on one TLS server.
	web bool
	// claire adds a second user, with her own login and Readeck, and no
	// configured collection. Needs web.
	claire bool
	// firmwareAPI, if set, turns firmware updates on, from the GitHub API at that URL.
	firmwareAPI string
}

func newEnvOpts(t *testing.T, o envOpts) *env {
	t.Helper()
	dir := t.TempDir()
	rd := newFakeReadeck(t)
	tokenFile := filepath.Join(dir, "readeck-token")
	if err := os.WriteFile(tokenFile, []byte(rd.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mf := newFakeMiniflux(t)
	mfTokenFile := filepath.Join(dir, "miniflux-token")
	if err := os.WriteFile(mfTokenFile, []byte(mf.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bo := newFakeBookOrbit(t)
	boTokenFile := filepath.Join(dir, "bookorbit-token")
	if err := os.WriteFile(boTokenFile, []byte(bo.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	mfJSON := fmt.Sprintf(`"miniflux": {"url": %q, "token_file": %q, "public_url": %q},`, mf.srv.URL, mfTokenFile, fakeMinifluxPublic)
	mfLibs := `,
				{"id": "flux", "name": "Flux", "sources": ["miniflux"],
					"status": "not_read", "sort": [{"field": "added", "desc": true}], "max_count": 3},
				{"id": "tech", "name": "Tech", "sources": ["readeck", "miniflux"], "labels": ["tech"],
					"status": "not_read"}`
	if !o.miniflux {
		mfJSON, mfLibs = "", ""
	}
	boJSON := fmt.Sprintf(`"bookorbit": {"url": %q, "token_file": %q},`, bo.srv.URL, boTokenFile)
	boLibs := `,
				{"id": "livres", "name": "Livres", "sources": ["bookorbit"],
					"status": "not_read", "sort": [{"field": "title"}]},
				{"id": "sf", "name": "SF", "sources": ["bookorbit"], "labels": ["sf"]}`
	if !o.bookorbit {
		boJSON, boLibs = "", ""
	}
	var (
		api            *httptest.Server
		issuer         *fakeIssuer
		webJSON, login string
		claireJSON     string
		claireRd       *fakeReadeck
	)
	if o.web {
		issuer = newFakeIssuer(t)
		api = httptest.NewUnstartedServer(nil)
		uiURL := "https://" + api.Listener.Addr().String()
		secretFile := filepath.Join(dir, "oidc-client-secret") // absolute: t.TempDir is
		if err := os.WriteFile(secretFile, []byte(issuerClientSecret+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		webJSON = fmt.Sprintf(`"web": {"url": %q, "device_url": %q, "oidc": {"issuer": %q, "client_id": %q, "client_secret_file": %q}},`,
			uiURL, uiURL, issuer.URL, issuerClientID, secretFile)
		login = fmt.Sprintf(`"login": %q,`, e2eLogin)
	}
	if o.claire {
		claireRd = newFakeReadeck(t)
		claireRd.token = "claire-readeck-token"
		claireTokenFile := filepath.Join(dir, "claire-readeck-token")
		if err := os.WriteFile(claireTokenFile, []byte(claireRd.token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		claireJSON = fmt.Sprintf(`, {"id": "claire", "login": "claire", "readeck": {"url": %q, "token_file": %q}}`,
			claireRd.srv.URL, claireTokenFile)
	}
	if o.firmwareAPI != "" {
		webJSON += fmt.Sprintf(`"firmware": {"repo": "Crocmagnon/reader-xteink", "api_url": %q},`, o.firmwareAPI)
	}
	cfgFile := filepath.Join(dir, "config.json")
	cfgJSON := fmt.Sprintf(`{
		"state_dir": %q,
		%s
		"users": [{
			"id": %q,
			%s
			"readeck": {"url": %q, "token_file": %q},
			%s
			%s
			"libraries": [
				{"id": "unread", "name": "Not read", "sources": ["readeck"],
					"status": "not_read", "sort": [{"field": "added", "desc": true}]}%s%s
			]
		}%s]
	}`, stateDir, webJSON, e2eUser, login, rd.srv.URL, tokenFile, mfJSON, boJSON, mfLibs, boLibs, claireJSON)
	if err := os.WriteFile(cfgFile, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	a, err := newApp(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	var polls *hub.ManualPolls
	if o.web {
		polls = hub.NewManualPolls(t.Context(), a.manualPoll(&http.Client{Timeout: 5 * time.Second}), log)
		t.Cleanup(polls.Wait)
		ui, err := a.webHandler(*cfg.Web, issuer.Client(), nil, polls)
		if err != nil {
			t.Fatal(err)
		}
		api.Config.Handler = a.rootHandler(ui)
		api.StartTLS()
	} else {
		api = httptest.NewServer(a.handler)
	}
	t.Cleanup(api.Close)
	dc := api.Client()
	dc.Timeout = 5 * time.Second
	e := &env{t: t, app: a, hc: &http.Client{Timeout: 5 * time.Second}, dc: dc, rd: rd, mf: mf, bo: bo,
		stateDir: stateDir, api: api, issuer: issuer, polls: polls, claireRd: claireRd}
	e.kobo = e.newDevice("Kobo", "kobo")
	e.x4 = e.newDevice("X4", "crosspoint")
	return e
}

func (e *env) newDevice(name, client string) *device {
	token, _, err := e.app.manage.AddDevice(e.t.Context(), e2eUser, name, hub.ClientType(client))
	if err != nil {
		e.t.Fatal(err)
	}
	return &device{e: e, name: name, token: token, docs: map[string]*localDoc{}}
}

func (e *env) poll() {
	e.t.Helper()
	if err := e.app.pollOnce(e.t.Context(), e.hc); err != nil {
		e.t.Fatalf("poll: %v", err)
	}
}

func (e *env) pollFails() {
	e.t.Helper()
	if err := e.app.pollOnce(e.t.Context(), e.hc); err == nil {
		e.t.Fatal("poll succeeded, want an error")
	}
}

// wantBodies checks the request bodies a fake upstream logged so far.
func wantBodies(t *testing.T, kind string, got, want []map[string]any) {
	t.Helper()
	if len(want) == 0 && len(got) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s bodies = %v, want %v", kind, got, want)
	}
}

// wantPatches checks every PATCH the fake Readeck accepted so far.
func (e *env) wantPatches(want ...map[string]any) {
	e.t.Helper()
	wantBodies(e.t, "PATCH", e.rd.patchLog(), want)
}

func docID(source, upstreamID string) string {
	return string(reading.DocumentIDFor(e2eUser, source, upstreamID))
}

func fluxID(entry int64) string { return docID("miniflux", fmt.Sprint(entry)) }

// The device protocol's JSON, as a client sees it.

type wirePosition struct {
	Format      int     `json:"format"`
	File        string  `json:"file"`
	Spine       int     `json:"spine"`
	Fraction    float64 `json:"fraction"`
	Approximate bool    `json:"approximate"`
}

type wireUpdate struct {
	ID          string        `json:"id"`
	DocumentID  string        `json:"document_id"`
	Cycle       int           `json:"cycle"`
	Kind        string        `json:"kind"`
	Position    *wirePosition `json:"position,omitempty"`
	BaseRev     int64         `json:"base_rev"`
	PrevWriteID string        `json:"prev_write_id,omitempty"`
	// NewCycleToken names the cycle a mark_unread opens.
	NewCycleToken string `json:"new_cycle_token,omitempty"`
}

type wireSave struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

type wireDoc struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Site        string         `json:"site"`
	Labels      []string       `json:"labels"`
	Series      string         `json:"series"`
	SeriesIndex float64        `json:"series_index"`
	AddedAt     time.Time      `json:"added_at"`
	File        string         `json:"file"`
	Ranks       map[string]int `json:"ranks"`
	State       struct {
		Cycle           int          `json:"cycle"`
		Status          string       `json:"status"`
		Position        wirePosition `json:"position"`
		PositionRev     int64        `json:"position_rev"`
		PositionWriteID string       `json:"position_write_id"`
	} `json:"state"`
}

type wireLibrary struct {
	ID    string `json:"id"`
	Group string `json:"group"`
}

type wireManifest struct {
	Libraries []wireLibrary `json:"libraries"`
	Groups    []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"groups"`
	Documents []wireDoc `json:"documents"`
	Saves     []struct {
		ID    string `json:"id"`
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	} `json:"saves"`
	Count    int  `json:"count"`
	Complete bool `json:"complete"`
}

// library lists the IDs of the documents in lib, by rank.
func (m wireManifest) library(lib string) []string {
	var docs []wireDoc
	for _, d := range m.Documents {
		if _, ok := d.Ranks[lib]; ok {
			docs = append(docs, d)
		}
	}
	slices.SortFunc(docs, func(a, b wireDoc) int { return a.Ranks[lib] - b.Ranks[lib] })
	ids := make([]string, len(docs))
	for i, d := range docs {
		ids[i] = d.ID
	}
	return ids
}

func (m wireManifest) doc(id string) (wireDoc, bool) {
	i := slices.IndexFunc(m.Documents, func(d wireDoc) bool { return d.ID == id })
	if i < 0 {
		return wireDoc{}, false
	}
	return m.Documents[i], true
}

// device is a minimal client: a queue of updates with random IDs, and per
// document the values it last adopted from a manifest.
type device struct {
	e           *env
	name, token string
	queue       []wireUpdate
	saves       []wireSave // sent with the queue when not empty
	docs        map[string]*localDoc
}

type localDoc struct {
	file      string
	cycle     int
	status    string
	spine     int
	fraction  float64
	baseRev   int64  // revision of the position last adopted
	lastWrite string // ID of this device's last position write
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (d *device) local(doc string) *localDoc {
	d.e.t.Helper()
	ld, ok := d.docs[doc]
	if !ok {
		d.e.t.Fatalf("%s does not hold %s", d.name, doc)
	}
	return ld
}

func (d *device) setPosition(doc string, fraction float64) {
	d.e.t.Helper()
	d.setPositionAt(doc, 0, fraction)
}

// setPositionAt sets a position in the file version the device holds.
func (d *device) setPositionAt(doc string, spine int, fraction float64) {
	d.e.t.Helper()
	ld := d.local(doc)
	u := wireUpdate{
		ID: randomID(), DocumentID: doc, Cycle: ld.cycle, Kind: "set_position",
		Position: &wirePosition{Format: 1, File: ld.file, Spine: spine, Fraction: fraction},
		BaseRev:  ld.baseRev, PrevWriteID: ld.lastWrite,
	}
	d.queue = append(d.queue, u)
	ld.lastWrite, ld.spine, ld.fraction = u.ID, spine, fraction
	if ld.status == "unread" && fraction > 0 {
		ld.status = "reading"
	}
}

func (d *device) markRead(doc string) {
	d.e.t.Helper()
	ld := d.local(doc)
	d.queue = append(d.queue, wireUpdate{ID: randomID(), DocumentID: doc, Cycle: ld.cycle, Kind: "mark_read"})
	ld.status = "read"
}

func (d *device) markUnread(doc string) {
	d.e.t.Helper()
	ld := d.local(doc)
	d.queue = append(d.queue, wireUpdate{ID: randomID(), DocumentID: doc, Cycle: ld.cycle, Kind: "mark_unread", NewCycleToken: randomID()})
	ld.status = "unread"
}

// send sends the queue and returns the answer's status and body.
func (d *device) send() (int, []byte) {
	d.e.t.Helper()
	held := map[string]string{}
	for id, ld := range d.docs {
		held[id] = ld.file
	}
	payload := map[string]any{"updates": d.queue, "held": held}
	if len(d.saves) > 0 {
		payload["saves"] = d.saves
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(d.e.t.Context(), http.MethodPost, d.e.api.URL+"/api/v1/sync", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+d.token)
	resp, err := d.e.dc.Do(req)
	if err != nil {
		d.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// post sends the queue and returns the checked manifest and its raw body.
func (d *device) post() (wireManifest, []byte) {
	d.e.t.Helper()
	status, raw := d.send()
	if status != http.StatusOK {
		d.e.t.Fatalf("%s sync: status %d: %s", d.name, status, raw)
	}
	var m wireManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		d.e.t.Fatalf("%s sync: %v", d.name, err)
	}
	if !m.Complete || m.Count != len(m.Documents) {
		d.e.t.Fatalf("%s sync: incomplete manifest %s", d.name, raw)
	}
	return m, raw
}

// sync sends the queue, drops it once answered, and adopts the manifest.
func (d *device) sync() wireManifest {
	d.e.t.Helper()
	m, _ := d.post()
	d.queue = nil
	d.adopt(m)
	return m
}

// syncLostAnswer sends the queue but never sees the answer: the queue stays.
func (d *device) syncLostAnswer() {
	d.e.t.Helper()
	d.post()
}

// adopt applies the manifest, except fields that still have queued updates;
// documents no longer listed are deleted.
func (d *device) adopt(m wireManifest) {
	docs := map[string]*localDoc{}
	for _, md := range m.Documents {
		ld, ok := d.docs[md.ID]
		if !ok {
			ld = &localDoc{cycle: md.State.Cycle}
		}
		if md.State.Cycle > ld.cycle { // a new cycle resets the local position
			ld.cycle, ld.spine, ld.fraction = md.State.Cycle, 0, 0
		}
		queuedPos := slices.ContainsFunc(d.queue, func(u wireUpdate) bool { return u.DocumentID == md.ID && u.Kind == "set_position" })
		queuedStatus := slices.ContainsFunc(d.queue, func(u wireUpdate) bool { return u.DocumentID == md.ID && u.Kind != "set_position" })
		if !queuedPos {
			ld.spine, ld.fraction, ld.baseRev = md.State.Position.Spine, md.State.Position.Fraction, md.State.PositionRev
		}
		if !queuedStatus {
			ld.status = md.State.Status
		}
		ld.file = md.File
		docs[md.ID] = ld
	}
	d.docs = docs
}

// download fetches a file the way a device does, returning the status and body.
func (d *device) download(file string) (int, []byte) {
	d.e.t.Helper()
	return d.get("/api/v1/files/" + file)
}

// get sends an authenticated GET and returns the answer's status and body.
func (d *device) get(path string) (int, []byte) {
	d.e.t.Helper()
	req, _ := http.NewRequestWithContext(d.e.t.Context(), http.MethodGet, d.e.api.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+d.token)
	resp, err := d.e.dc.Do(req)
	if err != nil {
		d.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// wantDoc checks the document is in m and returns it.
func wantDoc(t *testing.T, m wireManifest, id string) wireDoc {
	t.Helper()
	d, ok := m.doc(id)
	if !ok {
		t.Fatalf("document %s missing from the manifest", id)
	}
	return d
}

func wantNoDoc(t *testing.T, m wireManifest, id string) {
	t.Helper()
	if _, ok := m.doc(id); ok {
		t.Fatalf("document %s still in the manifest", id)
	}
}

func wantState(t *testing.T, d wireDoc, status string, fraction float64) {
	t.Helper()
	if d.State.Status != status || d.State.Position.Fraction != fraction {
		t.Fatalf("state = %s at %v, want %s at %v", d.State.Status, d.State.Position.Fraction, status, fraction)
	}
}

// epubHas fails unless body is a zip with a chapter containing marker.
func epubHas(t *testing.T, body []byte, marker string) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("download is not an EPUB: %v", err)
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, ".xhtml") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		if bytes.Contains(b, []byte(marker)) {
			return
		}
	}
	t.Fatalf("no chapter contains %q", marker)
}

func TestE2E_ReadeckToDevice(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()

	m, raw := e.kobo.post()
	if !bytes.HasSuffix(bytes.TrimSpace(raw), []byte(`"complete":true}`)) {
		t.Fatalf("complete is not the last key: %s", raw)
	}
	d := wantDoc(t, m, docID("readeck", "b1"))
	if d.Title != "First" {
		t.Errorf("title = %q", d.Title)
	}
	wantState(t, d, "unread", 0)
	status, body := e.kobo.download(d.File)
	if status != http.StatusOK {
		t.Fatalf("download = %d", status)
	}
	epubHas(t, body, "b1")
	e.wantPatches() // first sight pushes nothing
}

func TestE2E_DeviceToReadeck(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()
	e.kobo.sync()

	e.kobo.setPosition(docID("readeck", "b1"), 0.5)
	m := e.kobo.sync()
	rev := wantDoc(t, m, docID("readeck", "b1")).State.PositionRev
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})

	e.rd.advance(time.Minute)
	e.poll() // reads our own push back
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})
	d := wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))
	wantState(t, d, "reading", 0.5)
	if d.State.PositionRev != rev || d.State.Position.Approximate {
		t.Fatalf("the echo changed the state: %+v", d.State)
	}
}

func TestE2E_SaveLinkToReadeck(t *testing.T) {
	e := newEnv(t)
	if _, raw := e.kobo.post(); !bytes.Contains(raw, []byte(`"saves":[]`)) {
		t.Fatalf("sync without saves: want \"saves\":[] in %s", raw)
	}

	e.kobo.saves = []wireSave{{ID: "s1", URL: "https://example.com/a"}}
	e.rd.setFail("POST /api/bookmarks", true)
	if m, _ := e.kobo.post(); len(m.Saves) != 0 || len(e.rd.urls()) != 0 {
		t.Fatalf("Readeck down: saves = %+v, bookmarks %v; want none, for the device to retry", m.Saves, e.rd.urls())
	}
	e.rd.setFail("POST /api/bookmarks", false)
	m, _ := e.kobo.post()
	if len(m.Saves) != 1 || m.Saves[0].ID != "s1" || !m.Saves[0].OK {
		t.Fatalf("saves = %+v, want s1 ok", m.Saves)
	}
	if urls := e.rd.urls(); !slices.Equal(urls, []string{"https://example.com/a"}) {
		t.Fatalf("bookmarks = %v", urls)
	}
	e.poll()
	if m := e.kobo.sync(); len(m.Documents) != 0 {
		t.Fatalf("the bookmark still loading is a document: %+v", m.Documents)
	}
}

func TestE2E_ReadOnDevice(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()
	e.kobo.sync()

	e.kobo.markRead(docID("readeck", "b1"))
	wantNoDoc(t, e.kobo.sync(), docID("readeck", "b1"))
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 100, "is_archived": true, "read_anchor": ""})
	if b := e.rd.bookmark("b1"); !b.IsArchived || b.ReadProgress != 100 {
		t.Fatalf("bookmark = archived %v at %d", b.IsArchived, b.ReadProgress)
	}
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 100, "is_archived": true, "read_anchor": ""})
	wantNoDoc(t, e.kobo.sync(), docID("readeck", "b1"))
}

func TestE2E_ArchiveAndUnarchiveInReadeck(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.rd.setProgress("b1", 40) // read on the web before reader-hub sees it
	e.poll()
	d := wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))
	wantState(t, d, "reading", 0.4)
	cycle := d.State.Cycle

	e.rd.setArchived("b1", true)
	e.poll()
	wantNoDoc(t, e.kobo.sync(), docID("readeck", "b1"))

	e.rd.setArchived("b1", false)
	e.poll()
	d = wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))
	wantState(t, d, "unread", 0)
	if d.State.Cycle != cycle+1 {
		t.Errorf("cycle = %d, want %d", d.State.Cycle, cycle+1)
	}
	patches := e.rd.patchLog()
	if len(patches) == 0 || patches[len(patches)-1]["read_progress"] != 0 {
		t.Fatalf("PATCH bodies = %v, want the last to set read_progress 0", patches)
	}
	if b := e.rd.bookmark("b1"); b.IsArchived || b.ReadProgress != 0 {
		t.Fatalf("bookmark = archived %v at %d", b.IsArchived, b.ReadProgress)
	}
	n := len(patches)
	e.poll()
	if got := len(e.rd.patchLog()); got != n {
		t.Fatalf("%d new PATCHes after the echo", got-n)
	}
}

func TestE2E_MarkAsReadOnTheWebNotUndone(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()
	e.rd.setProgress("b1", 100) // "Mark as read" in Readeck's web UI, not archived
	e.poll()
	e.poll()
	e.wantPatches()
	if b := e.rd.bookmark("b1"); b.ReadProgress != 100 {
		t.Fatalf("read_progress = %d, want 100", b.ReadProgress)
	}
	wantState(t, wantDoc(t, e.kobo.sync(), docID("readeck", "b1")), "reading", 1)
}

func TestE2E_Failures(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()
	e.kobo.sync()
	e.kobo.setPosition(docID("readeck", "b1"), 0.5)
	e.kobo.sync()

	e.rd.setFail("PATCH /api/bookmarks/b1", true)
	e.pollFails()
	e.wantPatches()
	e.rd.setFail("PATCH /api/bookmarks/b1", false)
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})

	e.rd.setFail("GET /api/bookmarks/b2/article", true)
	e.rd.add("b2", "Second", "b2")
	e.rd.add("b3", "Third", "b3")
	e.pollFails()
	_, retry, err := e.app.store.Cursor(t.Context(), e2eUser, "readeck")
	if err != nil || !slices.Equal(retry, []string{"b2"}) {
		t.Fatalf("retry set = %v, %v; want [b2]", retry, err)
	}
	m := e.kobo.sync()
	wantNoDoc(t, m, docID("readeck", "b2"))
	wantDoc(t, m, docID("readeck", "b3"))

	// A later change moves the cursor a minute past b2, out of the overlap:
	// from now on only the retry set brings b2 back.
	e.rd.advance(time.Minute)
	e.rd.setProgress("b3", 10)
	e.pollFails()
	if _, retry, _ := e.app.store.Cursor(t.Context(), e2eUser, "readeck"); !slices.Equal(retry, []string{"b2"}) {
		t.Fatalf("retry set = %v, want [b2]", retry)
	}
	e.rd.setFail("GET /api/bookmarks/b2/article", false)
	e.poll()
	d := wantDoc(t, e.kobo.sync(), docID("readeck", "b2"))
	status, body := e.kobo.download(d.File)
	if status != http.StatusOK {
		t.Fatalf("download = %d", status)
	}
	epubHas(t, body, "b2")
}

func TestE2E_LostAckEchoRecognised(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()
	e.kobo.sync()
	// 0.496 is pushed as 50: read back as a web gesture, 0.50 would be further
	// and replace the device's exact position with an approximate one.
	e.kobo.setPosition(docID("readeck", "b1"), 0.496)
	before := wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))

	e.rd.setLostAck("PATCH /api/bookmarks/b1", true)
	e.pollFails() // Readeck applied the PATCH, reader-hub saw a 500
	e.rd.setLostAck("PATCH /api/bookmarks/b1", false)
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})

	e.poll() // sees 50 come back: our pending push, not a web gesture
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})
	after := wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))
	if !reflect.DeepEqual(after.State, before.State) {
		t.Fatalf("state changed: %+v, want %+v", after.State, before.State)
	}
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})
}

func TestE2E_DeletedWhileDeviceOffline(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()
	file := wantDoc(t, e.kobo.sync(), docID("readeck", "b1")).File

	e.kobo.setPosition(docID("readeck", "b1"), 0.6) // offline: not sent
	e.rd.remove("b1")
	e.poll()
	wantNoDoc(t, e.kobo.sync(), docID("readeck", "b1"))
	e.poll()
	e.wantPatches()
	if status, _ := e.kobo.download(file); status != http.StatusNotFound {
		t.Fatalf("download of a deleted document: status %d, want 404", status)
	}
}

func TestE2E_LostAnswerResend(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()
	rev := wantDoc(t, e.kobo.sync(), docID("readeck", "b1")).State.PositionRev

	// Applied twice, the first update would win again as the furthest and bump
	// the revision twice more.
	e.kobo.setPosition(docID("readeck", "b1"), 0.8)
	e.kobo.setPosition(docID("readeck", "b1"), 0.2)
	e.kobo.syncLostAnswer()
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 20, "read_anchor": ""})
	d := wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))
	wantState(t, d, "reading", 0.2)
	if d.State.PositionRev != rev+2 {
		t.Fatalf("position_rev = %d, want %d: the replay was applied", d.State.PositionRev, rev+2)
	}
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 20, "read_anchor": ""})
}

func TestE2E_TwoOfflineDevicesRace(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.rd.add("b2", "Second", "b2")
	e.poll()
	doc := docID("readeck", "b1")
	if !reflect.DeepEqual(e.kobo.sync(), e.x4.sync()) {
		t.Fatal("the devices got different manifests")
	}

	e.kobo.setPosition(doc, 0.6)
	e.x4.setPosition(doc, 0.4)
	wantState(t, wantDoc(t, e.x4.sync(), doc), "reading", 0.4)
	wantState(t, wantDoc(t, e.kobo.sync(), doc), "reading", 0.6)
	wantState(t, wantDoc(t, e.x4.sync(), doc), "reading", 0.6)
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 60, "read_anchor": ""})

	e.x4.setPosition(doc, 0.2) // backward, from the current state
	wantState(t, wantDoc(t, e.x4.sync(), doc), "reading", 0.2)
	wantState(t, wantDoc(t, e.kobo.sync(), doc), "reading", 0.2)
	e.poll()
	if b := e.rd.bookmark("b1"); b.ReadProgress != 20 {
		t.Fatalf("read_progress = %d, want 20", b.ReadProgress)
	}

	// The reverse order: the furthest arrives first and must not be undone by
	// the nearer one arriving last. The X4 last adopted b2 before the Kobo's write.
	doc2 := docID("readeck", "b2")
	e.kobo.setPosition(doc2, 0.6)
	wantState(t, wantDoc(t, e.kobo.sync(), doc2), "reading", 0.6)
	e.x4.setPosition(doc2, 0.4)
	wantState(t, wantDoc(t, e.x4.sync(), doc2), "reading", 0.6)
	wantState(t, wantDoc(t, e.kobo.sync(), doc2), "reading", 0.6)
	e.poll()
	if b := e.rd.bookmark("b2"); b.ReadProgress != 60 {
		t.Fatalf("b2 read_progress = %d, want 60", b.ReadProgress)
	}
}

func TestE2E_OfflineDeviceVsReadeckWeb(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", "b1")
	e.poll()
	doc := docID("readeck", "b1")
	e.kobo.sync()
	e.kobo.setPosition(doc, 0.3)
	e.kobo.sync()
	e.poll()

	e.rd.setProgress("b1", 70) // the web, while the Kobo is offline
	e.poll()
	e.kobo.setPosition(doc, 0.35) // based on the old revision
	d := wantDoc(t, e.kobo.sync(), doc)
	wantState(t, d, "reading", 0.7)

	e.rd.setProgress("b1", 3) // the web reopens at the top
	e.poll()
	e.rd.setProgress("b1", 0)
	e.poll()
	wantState(t, wantDoc(t, e.kobo.sync(), doc), "reading", 0.7)

	e.kobo.setPosition(doc, 0.8) // offline again, queued
	e.rd.setArchived("b1", true)
	e.poll()
	wantNoDoc(t, e.kobo.sync(), doc)
	e.poll()
	if b := e.rd.bookmark("b1"); !b.IsArchived || b.ReadProgress != 100 {
		t.Fatalf("bookmark = archived %v at %d, want archived at 100", b.IsArchived, b.ReadProgress)
	}
	st, err := e.app.store.State(t.Context(), e2eUser, reading.DocumentID(doc))
	if err != nil || st.Status() != reading.Read {
		t.Fatalf("state = %v, %v; want read", st.Status(), err)
	}
}

func TestE2E_FirstImportOfManyBookmarks(t *testing.T) {
	e := newEnv(t)
	for i := range 300 {
		e.rd.add(fmt.Sprint("b", i), "Title", fmt.Sprint(i))
	}
	e.poll()
	cur, retry, err := e.app.store.Cursor(t.Context(), e2eUser, "readeck")
	if err != nil || !cur.Equal(e.rd.now) || len(retry) != 0 {
		t.Fatalf("cursor = %v, retry %v, %v; want %v and no retry", cur, retry, err, e.rd.now)
	}
	if n := len(e.kobo.sync().Documents); n != 300 {
		t.Fatalf("%d documents, want 300", n)
	}
}

// Miniflux scenarios.

// wantPuts checks every PUT /v1/entries the fake Miniflux received so far.
func (e *env) wantPuts(want ...map[string]any) {
	e.t.Helper()
	wantBodies(e.t, "PUT", e.mf.putLog(), want)
}

func put(entry int64, status string) map[string]any {
	return map[string]any{"entry_ids": []any{float64(entry)}, "status": status}
}

func wantLibrary(t *testing.T, m wireManifest, lib string, want ...string) {
	t.Helper()
	if got := m.library(lib); !slices.Equal(got, want) {
		t.Fatalf("library %s = %v, want %v", lib, got, want)
	}
}

func TestE2E_MinifluxToDevice(t *testing.T) {
	e := newEnv(t)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(fakePNG) }))
	t.Cleanup(other.Close)
	id := e.mf.add("An entry", "news", `<p>Hello<br>world</p>`+
		`<img src="`+fakeMinifluxPublic+`/proxy/abc/pic.png" alt="Proxied">`+
		`<img src="`+other.URL+`/chart.png" alt="Local chart">`)
	e.poll()

	m := e.kobo.sync()
	wantLibrary(t, m, "flux", fluxID(id))
	d := wantDoc(t, m, fluxID(id))
	if d.Title != "An entry" || d.Site != "News Feed" {
		t.Errorf("title, site = %q, %q", d.Title, d.Site)
	}
	wantState(t, d, "unread", 0)
	status, body := e.kobo.download(d.File)
	if status != http.StatusOK {
		t.Fatalf("download: status %d", status)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	var opf, chapter string
	var images [][]byte
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		switch {
		case strings.HasSuffix(f.Name, ".opf"):
			opf = string(b)
		case strings.HasSuffix(f.Name, ".xhtml") && strings.Contains(f.Name, "entry"):
			chapter = string(b)
		case strings.Contains(f.Name, "Images/"):
			images = append(images, b)
		}
	}
	if n := strings.Count(opf, "<itemref"); n != 1 {
		t.Errorf("%d itemref, want 1:\n%s", n, opf)
	}
	if len(images) != 1 || !bytes.Equal(images[0], fakePNG) {
		t.Errorf("embedded images = %d, want the proxied PNG only", len(images))
	}
	if strings.Count(chapter, "<img") != 1 || !strings.Contains(chapter, "Local chart") {
		t.Errorf("chapter should keep one image and the dropped one's alt text:\n%s", chapter)
	}
	if err := xml.Unmarshal([]byte(chapter), new(struct{})); err != nil {
		t.Errorf("chapter is not well-formed XML: %v", err)
	}
	e.wantPuts()
}

func TestE2E_MinifluxFirstImportSkipsRead(t *testing.T) {
	e := newEnv(t)
	one := e.mf.add("One", "news", "<p>1</p>")
	two := e.mf.add("Two", "news", "<p>2</p>")
	e.mf.setStatus(two, "read")
	// The first poll comes later than the overlap: the next one starts after
	// entry 2's last change.
	e.mf.advance(time.Minute)
	e.poll()
	m := e.kobo.sync()
	wantLibrary(t, m, "flux", fluxID(one))
	if _, found, _ := e.app.store.Document(t.Context(), e2eUser, reading.DocumentID(fluxID(two))); found {
		t.Fatal("the read entry was imported on first sight")
	}

	e.mf.advance(time.Minute)
	e.poll() // an unchanged read entry stays out
	if _, found, _ := e.app.store.Document(t.Context(), e2eUser, reading.DocumentID(fluxID(two))); found {
		t.Fatal("the read entry was imported without a change")
	}

	e.mf.advance(time.Minute)
	e.mf.star(two)
	e.poll()
	if _, found, err := e.app.store.Document(t.Context(), e2eUser, reading.DocumentID(fluxID(two))); !found || err != nil {
		t.Fatalf("entry 2 not imported once changed: %v", err)
	}
	st, err := e.app.store.State(t.Context(), e2eUser, reading.DocumentID(fluxID(two)))
	if err != nil || st.Status() != reading.Read {
		t.Fatalf("state = %v, %v; want read", st.Status(), err)
	}
	m = e.kobo.sync()
	wantLibrary(t, m, "flux", fluxID(one))
	if d, ok := m.doc(fluxID(two)); ok && len(d.Ranks) != 0 {
		t.Fatalf("read entry in libraries %v", d.Ranks)
	}
	e.wantPuts()
}

func TestE2E_ReadOnDeviceMarksMinifluxRead(t *testing.T) {
	e := newEnv(t)
	id := e.mf.add("One", "news", "<p>1</p>")
	e.poll()
	e.kobo.sync()

	e.kobo.markRead(fluxID(id))
	e.kobo.sync()
	e.poll()
	e.wantPuts(put(id, "read"))
	if got := e.mf.entry(id).Status; got != "read" {
		t.Fatalf("entry status = %s, want read", got)
	}
	m := e.kobo.sync()
	wantLibrary(t, m, "flux")
	before, _ := e.kobo.post()

	e.mf.advance(time.Minute)
	e.mf.star(id) // a fresh change past the cursor overlap: the echo is listed again
	e.poll()
	e.poll()
	e.wantPuts(put(id, "read"))
	after, _ := e.kobo.post()
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("the echo changed what devices see: %+v, want %+v", after, before)
	}
}

func TestE2E_ReadingNotPushedToMiniflux(t *testing.T) {
	e := newEnv(t)
	id := e.mf.add("One", "news", "<p>1</p>")
	e.poll()
	e.kobo.sync()
	e.kobo.setPosition(fluxID(id), 0.5)
	e.kobo.sync()
	e.poll()
	e.poll()
	e.wantPuts()
	wantState(t, wantDoc(t, e.kobo.sync(), fluxID(id)), "reading", 0.5)
}

func TestE2E_MinifluxWebReadAndUnread(t *testing.T) {
	e := newEnv(t)
	id := e.mf.add("One", "news", "<p>1</p>")
	e.poll()
	cycle := wantDoc(t, e.kobo.sync(), fluxID(id)).State.Cycle

	e.mf.advance(time.Minute)
	e.mf.setStatus(id, "read") // opened on the web
	e.poll()
	wantLibrary(t, e.kobo.sync(), "flux")

	e.mf.advance(time.Minute)
	e.mf.setStatus(id, "unread")
	e.poll()
	m := e.kobo.sync()
	wantLibrary(t, m, "flux", fluxID(id))
	d := wantDoc(t, m, fluxID(id))
	wantState(t, d, "unread", 0)
	if d.State.Cycle != cycle+1 {
		t.Errorf("cycle = %d, want %d", d.State.Cycle, cycle+1)
	}
	e.poll()
	e.wantPuts()
}

func TestE2E_FluxMaxCount(t *testing.T) {
	e := newEnv(t)
	a := e.mf.add("A", "news", "<p>A</p>")
	b := e.mf.add("B", "news", "<p>B</p>")
	c := e.mf.add("C", "news", "<p>C</p>")
	e.poll()
	wantLibrary(t, e.kobo.sync(), "flux", fluxID(c), fluxID(b), fluxID(a))

	e.kobo.setPosition(fluxID(a), 0.3)
	e.kobo.sync()
	e.mf.advance(time.Minute)
	d := e.mf.add("D", "news", "<p>D</p>")
	ee := e.mf.add("E", "news", "<p>E</p>")
	e.poll()
	m := e.kobo.sync()
	wantLibrary(t, m, "flux", fluxID(ee), fluxID(d), fluxID(c), fluxID(a))
	if r := wantDoc(t, m, fluxID(a)).Ranks["flux"]; r != 3 {
		t.Errorf("A's rank = %d, want 3", r)
	}

	e.kobo.markRead(fluxID(a))
	wantLibrary(t, e.kobo.sync(), "flux", fluxID(ee), fluxID(d), fluxID(c))
}

func TestE2E_MinifluxPurge(t *testing.T) {
	e := newEnv(t)
	id := e.mf.add("One", "news", "<p>1</p>")
	e.poll()
	doc := fluxID(id)
	file := wantDoc(t, e.kobo.sync(), doc).File
	e.kobo.markRead(doc)
	e.kobo.sync()
	e.poll()

	e.mf.purge(id)
	e.poll()
	e.wantLive(doc, false)
	wantNoDoc(t, e.kobo.sync(), doc)
	if status, _ := e.kobo.download(file); status != http.StatusNotFound {
		t.Fatalf("download of a purged document: status %d, want 404", status)
	}
	if _, err := os.Stat(filepath.Join(e.stateDir, "files", file)); !os.IsNotExist(err) {
		t.Fatalf("file still on disk: %v", err)
	}
	// A device that still held it sends a late update: accepted, without effect.
	e.kobo.queue = append(e.kobo.queue, wireUpdate{ID: randomID(), DocumentID: doc, Cycle: 1, Kind: "mark_unread"})
	e.kobo.sync()

	e.mf.advance(time.Minute)
	var ids []int64
	for range 20 {
		ids = append(ids, e.mf.add("Bulk", "news", "<p>x</p>"))
	}
	e.poll()
	e.mf.purge(ids[:15]...)
	e.pollFails()
	for _, i := range ids {
		e.wantLive(fluxID(i), true)
	}

	e.app.poller.ConfirmDeletions = true
	e.poll()
	for _, i := range ids {
		e.wantLive(fluxID(i), i > ids[14])
	}
}

// wantLive checks the stored document is live (not soft-deleted) or not; flux's
// max_count keeps most of them out of the manifest.
func (e *env) wantLive(doc string, live bool) {
	e.t.Helper()
	d, found, err := e.app.store.Document(e.t.Context(), e2eUser, reading.DocumentID(doc))
	if err != nil || !found || d.Deleted == live {
		e.t.Fatalf("document %s: found %v, deleted %v, %v; want live %v", doc, found, d.Deleted, err, live)
	}
}

func TestE2E_TwoSourcesOneLibrary(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "Bookmark", "b1")
	e.rd.change("b1", func(b *fakeBookmark) { b.Labels = []string{"tech"} })
	id := e.mf.add("Entry", "tech", "<p>1</p>")
	e.poll()
	m := e.kobo.sync()
	if got := m.library("tech"); len(got) != 2 || !slices.Contains(got, docID("readeck", "b1")) || !slices.Contains(got, fluxID(id)) {
		t.Fatalf("tech = %v, want the bookmark and the entry", got)
	}

	e.kobo.markRead(docID("readeck", "b1"))
	e.kobo.markRead(fluxID(id))
	e.kobo.sync()
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 100, "is_archived": true, "read_anchor": ""})
	e.wantPuts(put(id, "read"))
	if pending, err := e.app.store.PendingOutbound(t.Context(), e2eUser); err != nil || len(pending) != 0 {
		t.Fatalf("still queued: %v, %v", pending, err)
	}
}

func TestE2E_ReadeckOnlyConfig(t *testing.T) {
	e := newEnvWith(t, false)
	e.mf.setDown(true) // any request to it would fail the poll
	e.rd.add("b1", "First", "b1")
	e.poll()
	e.kobo.sync()
	e.kobo.markRead(docID("readeck", "b1"))
	wantNoDoc(t, e.kobo.sync(), docID("readeck", "b1"))
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 100, "is_archived": true, "read_anchor": ""})
}

func TestE2E_ReadeckDownDoesNotBlockMiniflux(t *testing.T) {
	e := newEnv(t)
	e.rd.setFail("GET /api/bookmarks/sync", true)
	id := e.mf.add("Entry", "news", "<p>1</p>")
	err := e.app.pollOnce(t.Context(), e.hc)
	if err == nil || !strings.Contains(err.Error(), "readeck") || strings.Contains(err.Error(), "miniflux") {
		t.Fatalf("poll error = %v, want Readeck's failure only", err)
	}
	wantLibrary(t, e.kobo.sync(), "flux", fluxID(id))
}

func TestE2E_MinifluxDownDoesNotBlockReadeck(t *testing.T) {
	e := newEnv(t)
	e.mf.setDown(true)
	e.rd.add("b1", "First", "b1")
	e.pollFails()
	wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))
}

func TestE2E_UnreadableTokenInSourceStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		spoil   func(file string) error
		wantErr string
	}{
		"missing": {spoil: os.Remove, wantErr: "miniflux-token"},
		"empty":   {spoil: func(f string) error { return os.WriteFile(f, []byte("\n"), 0o600) }, wantErr: "empty"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			if err := tc.spoil(filepath.Join(filepath.Dir(e.stateDir), "miniflux-token")); err != nil {
				t.Fatal(err)
			}
			e.rd.add("b1", "First", "b1")
			e.pollFails()
			wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))
			statuses, err := e.app.manage.SourceStatuses(t.Context(), e2eUser)
			if err != nil {
				t.Fatal(err)
			}
			for _, st := range statuses {
				switch st.Source {
				case "miniflux":
					if st.ErrorSince.IsZero() || !strings.Contains(st.Error, tc.wantErr) {
						t.Errorf("miniflux status = %+v, want an error with %q", st, tc.wantErr)
					}
				case "readeck":
					if st.Error != "" || st.LastSuccess.IsZero() {
						t.Errorf("readeck status = %+v, want a success", st)
					}
				}
			}
		})
	}
}

func TestE2E_BulkMarkReadOnTheWeb(t *testing.T) {
	e := newEnv(t)
	var ids []int64
	for range 5 {
		ids = append(ids, e.mf.add("Entry", "news", "<p>x</p>"))
	}
	e.poll()
	if n := len(e.kobo.sync().library("flux")); n != 3 {
		t.Fatalf("flux holds %d, want 3", n)
	}
	e.mf.advance(time.Minute)
	e.mf.markAllRead()
	e.poll()
	wantLibrary(t, e.kobo.sync(), "flux")
	for _, i := range ids {
		st, err := e.app.store.State(t.Context(), e2eUser, reading.DocumentID(fluxID(i)))
		if err != nil || st.Status() != reading.Read {
			t.Fatalf("entry %d: state %v, %v; want read", i, st.Status(), err)
		}
	}
	e.wantPuts()
}

// BookOrbit scenarios.

func bookID(id int64) string { return docID("bookorbit", fmt.Sprint(id)) }

func epubFile(b []byte) fakeBookFile { return fakeBookFile{format: "epub", bytes: b} }

// wantNoBookOrbitWrites checks the fake BookOrbit received no PATCH and no PUT.
func (e *env) wantNoBookOrbitWrites() {
	e.t.Helper()
	if p, u := e.bo.patchLog(), e.bo.putLog(); len(p) != 0 || len(u) != 0 {
		e.t.Fatalf("BookOrbit got PATCH %v and PUT %v, want none", p, u)
	}
}

func (e *env) wantStatus(doc string, want reading.Status) reading.State {
	e.t.Helper()
	st, err := e.app.store.State(e.t.Context(), e2eUser, reading.DocumentID(doc))
	if err != nil || st.Status() != want {
		e.t.Fatalf("%s: state %v, %v; want %v", doc, st.Status(), err, want)
	}
	return st
}

func TestE2E_BookOrbitToDevice(t *testing.T) {
	e := newEnv(t)
	content := testEPUB("One", "Two", "Three")
	id := e.bo.add("Dune", []string{"sf"}, epubFile(content))
	pdf := e.bo.add("Scan", []string{"sf"}, fakeBookFile{format: "pdf", bytes: []byte("%PDF-1.7")}, epubFile(testEPUB("x")))
	gone := e.bo.add("Gone", []string{"sf"}, epubFile(testEPUB("y")))
	e.bo.change(gone, func(b *fakeBook) { b.status = "missing" })
	e.poll()

	m := e.kobo.sync()
	wantLibrary(t, m, "livres", bookID(id))
	wantLibrary(t, m, "sf", bookID(id))
	wantNoDoc(t, m, bookID(pdf))
	wantNoDoc(t, m, bookID(gone))
	d := wantDoc(t, m, bookID(id))
	if d.Title != "Dune" || !slices.Equal(d.Labels, []string{"sf"}) || !d.AddedAt.Equal(e.bo.book(id).addedAt) {
		t.Errorf("title %q, labels %v, added_at %v; want Dune, [sf], %v", d.Title, d.Labels, d.AddedAt, e.bo.book(id).addedAt)
	}
	wantState(t, d, "unread", 0)
	if status, body := e.kobo.download(d.File); status != http.StatusOK || !bytes.Equal(body, content) {
		t.Fatalf("download = %d, %d bytes; want the book's %d bytes", status, len(body), len(content))
	}
	e.wantNoBookOrbitWrites()
}

func TestE2E_BookStatusFromBookOrbit(t *testing.T) {
	e := newEnv(t)
	first := e.bo.add("A", nil, epubFile(testEPUB("One", "Two", "Three")))
	second := e.bo.add("B", nil, epubFile(testEPUB("One", "Two", "Three")))
	e.poll()
	wantLibrary(t, e.kobo.sync(), "livres", bookID(first), bookID(second))
	cycle := e.wantStatus(bookID(first), reading.Unread).Cycle()

	e.bo.setStatus(first, "read")
	e.poll()
	wantLibrary(t, e.kobo.sync(), "livres", bookID(second))
	e.wantStatus(bookID(first), reading.Read)

	e.bo.read(second, 99) // BookOrbit derives an auto read
	e.poll()
	d := wantDoc(t, e.kobo.sync(), bookID(second))
	if p := d.State.Position; d.State.Status != "reading" || p.Spine != 2 || !p.Approximate {
		t.Fatalf("state = %+v, want reading, approximate in the last chapter", d.State)
	}

	e.bo.setStatus(first, "unread")
	e.poll()
	m := e.kobo.sync()
	wantLibrary(t, m, "livres", bookID(first), bookID(second))
	d = wantDoc(t, m, bookID(first))
	wantState(t, d, "unread", 0)
	if d.State.Cycle != cycle+1 {
		t.Errorf("cycle = %d, want %d", d.State.Cycle, cycle+1)
	}
	e.poll()
	e.wantNoBookOrbitWrites()
}

func TestE2E_BookOrbitDownDoesNotBlockReadeck(t *testing.T) {
	e := newEnv(t)
	e.bo.add("A", nil, epubFile(testEPUB("One")))
	e.bo.setUnauthorized(true)
	e.rd.add("b1", "First", "b1")
	err := e.app.pollOnce(t.Context(), e.hc)
	if err == nil || !strings.Contains(err.Error(), "bookorbit refused the API key") {
		t.Fatalf("poll error = %v, want BookOrbit's key error", err)
	}
	wantDoc(t, e.kobo.sync(), docID("readeck", "b1"))
}

// chapters returns chapters of the given text lengths, each of a distinct letter.
func chapters(lengths ...int) []string {
	out := make([]string, len(lengths))
	for i, n := range lengths {
		out[i] = strings.Repeat(string(rune('a'+i)), n)
	}
	return out
}

func progressPut(file int64, pct float64) map[string]any {
	return map[string]any{"writes": []any{map[string]any{"fileId": file, "percentage": pct}}}
}

func statusPatch(book int64, status string) map[string]any {
	return map[string]any{"book": book, "status": status}
}

func (e *env) wantBookOrbitWrites(patches, puts []map[string]any) {
	e.t.Helper()
	wantBodies(e.t, "PATCH", e.bo.patchLog(), patches)
	wantBodies(e.t, "PUT", e.bo.putLog(), puts)
}

func TestE2E_BookProgressPushed(t *testing.T) {
	e := newEnv(t)
	id := e.bo.add("Dune", nil, epubFile(testEPUB(chapters(100, 300, 100)...)))
	file := e.bo.book(id).files[0].id
	doc := bookID(id)
	e.poll()
	e.kobo.sync()

	e.kobo.setPositionAt(doc, 1, 0.5)
	e.kobo.sync()
	e.poll()
	e.wantBookOrbitWrites(nil, []map[string]any{progressPut(file, 50)}) // (100 + 150) / 500
	e.poll()                                                            // reads its own push back
	e.wantBookOrbitWrites(nil, []map[string]any{progressPut(file, 50)})

	e.kobo.setPositionAt(doc, 2, 0.99) // 99.8 %, capped below BookOrbit's 98 % threshold
	e.kobo.sync()
	e.poll()
	e.poll()
	e.wantBookOrbitWrites(nil, []map[string]any{progressPut(file, 50), progressPut(file, 97)})

	e.kobo.markRead(doc)
	e.kobo.sync()
	e.poll()
	e.poll()
	e.wantBookOrbitWrites([]map[string]any{statusPatch(id, "read")},
		[]map[string]any{progressPut(file, 50), progressPut(file, 97)})
}

// 33.3 is not exact in float32: BookOrbit reads it back as 33.29999923706055.
func TestE2E_BookProgressFloat32Echo(t *testing.T) {
	e := newEnv(t)
	id := e.bo.add("Dune", nil, epubFile(testEPUB(chapters(100, 200)...)))
	file := e.bo.book(id).files[0].id
	e.poll()
	e.kobo.sync()

	e.kobo.setPositionAt(bookID(id), 1, 0) // 100 / 300
	e.kobo.sync()
	e.poll()
	if got := e.bo.book(id).progress; float64(got) == 33.3 {
		t.Fatalf("BookOrbit holds %v, want a float32 that is not 33.3", got)
	}
	e.poll()
	e.poll()
	e.wantBookOrbitWrites(nil, []map[string]any{progressPut(file, 33.3)})
}

func TestE2E_BookRereadAfterUnread(t *testing.T) {
	e := newEnv(t)
	id := e.bo.add("Dune", []string{"sf"}, epubFile(testEPUB(chapters(100, 100, 100)...)))
	file := e.bo.book(id).files[0].id
	doc := bookID(id)
	e.bo.read(id, 97)
	e.bo.setStatus(id, "read")
	e.poll()
	wantState(t, wantDoc(t, e.kobo.sync(), doc), "read", 0)

	e.kobo.markUnread(doc)
	e.kobo.sync()
	e.poll()
	e.wantBookOrbitWrites([]map[string]any{statusPatch(id, "unread")}, nil)

	e.kobo.setPositionAt(doc, 1, 0.5)
	e.kobo.sync()
	e.poll()
	e.wantBookOrbitWrites([]map[string]any{statusPatch(id, "unread"), statusPatch(id, "reading")},
		[]map[string]any{progressPut(file, 50)})
	if b := e.bo.book(id); b.readStatus != "rereading" || !b.manual {
		t.Fatalf("BookOrbit status = %s (manual %v), want a manual rereading", b.readStatus, b.manual)
	}
	e.poll()
	e.wantBookOrbitWrites([]map[string]any{statusPatch(id, "unread"), statusPatch(id, "reading")},
		[]map[string]any{progressPut(file, 50)})
	d := wantDoc(t, e.kobo.sync(), doc)
	if p := d.State.Position; d.State.Status != "reading" || p.Spine != 1 || p.Fraction != 0.5 || p.Approximate {
		t.Fatalf("state = %+v, want reading at spine 1, 0.5", d.State)
	}
}

func TestE2E_BookNewVersion(t *testing.T) {
	e := newEnv(t)
	id := e.bo.add("Dune", nil, epubFile(testEPUB("One", "Two", "Three")))
	doc := bookID(id)
	e.poll()
	e.kobo.sync()
	e.kobo.setPositionAt(doc, 1, 0.5)
	old := e.kobo.sync()
	oldFile := wantDoc(t, old, doc).File

	e.bo.replaceFile(id, testEPUB("One", "Inserted", "Two", "Three"))
	e.kobo.setPositionAt(doc, 1, 0.6) // still in the old version, not synced yet
	e.poll()
	d := wantDoc(t, e.kobo.sync(), doc)
	if d.File == oldFile {
		t.Fatal("the manifest still names the old version")
	}
	if p := d.State.Position; p.File != d.File || p.Spine != 2 || p.Fraction != 0.6 || p.Approximate {
		t.Fatalf("position = %+v, want spine 2 at 0.6 in %s, not approximate", p, d.File)
	}
	if ld := e.kobo.local(doc); ld.file != d.File || ld.spine != 2 {
		t.Fatalf("device holds %s at spine %d, want %s at spine 2", ld.file, ld.spine, d.File)
	}
	if status, _ := e.kobo.download(oldFile); status != http.StatusNotFound {
		t.Fatalf("download of the old version: status %d, want 404", status)
	}

	e.bo.replaceFile(id, testEPUBMeta(`<title>Dune</title>`, "One", "Inserted", "Two", "Three"))
	e.poll()
	if got := wantDoc(t, e.kobo.sync(), doc).File; got != d.File {
		t.Fatalf("file = %s after a metadata rewrite, want %s unchanged", got, d.File)
	}
}

func TestE2E_BookDeleted(t *testing.T) {
	e := newEnv(t)
	id := e.bo.add("Dune", nil, epubFile(testEPUB("One", "Two", "Three")))
	doc := bookID(id)
	e.poll()
	file := wantDoc(t, e.kobo.sync(), doc).File
	e.kobo.setPositionAt(doc, 1, 0.5)
	e.kobo.sync()
	e.poll()

	b := e.bo.book(id)
	e.bo.remove(id)
	e.poll()
	e.wantLive(doc, false)
	wantNoDoc(t, e.kobo.sync(), doc)
	if status, _ := e.kobo.download(file); status != http.StatusNotFound {
		t.Fatalf("download of a deleted book: status %d, want 404", status)
	}

	// Restored with a chapter inserted: the position follows its chapter.
	e.bo.restore(b)
	e.bo.replaceFile(id, testEPUB("One", "Inserted", "Two", "Three"))
	e.poll()
	e.wantLive(doc, true)
	d := wantDoc(t, e.kobo.sync(), doc)
	if p := d.State.Position; p.File != d.File || p.Spine != 2 || p.Fraction != 0.5 || p.Approximate {
		t.Fatalf("position = %+v, want spine 2 at 0.5 in %s, not approximate", p, d.File)
	}

	var ids []int64
	for range 20 {
		ids = append(ids, e.bo.add("Bulk", nil, epubFile(testEPUB("x"))))
	}
	e.poll()
	e.bo.remove(ids[:15]...)
	e.pollFails()
	for _, i := range ids {
		e.wantLive(bookID(i), true)
	}

	e.app.poller.ConfirmDeletions = true
	e.poll()
	for _, i := range ids {
		e.wantLive(bookID(i), i > ids[14])
	}
}

// seriesLibrary creates a BookOrbit collection sorted by series and returns its ID.
func (e *env) seriesLibrary() string {
	e.t.Helper()
	id, err := e.app.manage.CreateLibrary(e.t.Context(), e2eUser, hub.Library{Status: hub.AllStatuses,
		Name: "Par série", Sources: []string{"bookorbit"}, Sort: []hub.SortKey{{Field: hub.SortSeries}},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return string(id)
}

func TestE2E_BookSeriesSort(t *testing.T) {
	e := newEnv(t)
	two := e.bo.add("Two", nil, epubFile(testEPUB("a")))
	one := e.bo.add("One", nil, epubFile(testEPUB("b")))
	none := e.bo.add("None", nil, epubFile(testEPUB("c")))
	e.bo.setSeries(two, "Arsène Lupin", 2)
	e.bo.setSeries(one, "Arsène Lupin", 1)
	lib := e.seriesLibrary()
	e.poll()
	wantLibrary(t, e.kobo.sync(), lib, bookID(one), bookID(two), bookID(none))
}

func TestE2E_BookGainsSeries(t *testing.T) {
	e := newEnv(t)
	a := e.bo.add("A", nil, epubFile(testEPUB("a")))
	b := e.bo.add("B", nil, epubFile(testEPUB("b")))
	e.bo.setSeries(b, "Saga", 1)
	lib := e.seriesLibrary()
	e.poll()
	wantLibrary(t, e.kobo.sync(), lib, bookID(b), bookID(a))
	e.bo.setSeries(a, "Saga", 0.5)
	e.poll()
	wantLibrary(t, e.kobo.sync(), lib, bookID(a), bookID(b))
}

func (e *env) createLabelGroup() string {
	e.t.Helper()
	gid, err := e.app.manage.CreateGroup(e.t.Context(), e2eUser, hub.Group{Name: "Veille",
		Repeat: &hub.Repeat{By: hub.RepeatLabel, Template: hub.Library{Status: hub.AllStatuses, Sources: []string{"readeck"},
			Sort: []hub.SortKey{{Field: hub.SortAdded, Desc: true}}}}})
	if err != nil {
		e.t.Fatal(err)
	}
	return string(gid)
}

func TestE2E_RepeatingGroupByLabel(t *testing.T) {
	e := newEnv(t)
	e.addLabelled("b1", "go")
	e.addLabelled("b2", "rust")
	gid := e.createLabelGroup()
	e.poll()
	m := e.kobo.sync()
	wantLibrary(t, m, gid+":go", docID("readeck", "b1"))
	wantLibrary(t, m, gid+":rust", docID("readeck", "b2"))
	for _, id := range []string{gid + ":go", gid + ":rust"} {
		i := slices.IndexFunc(m.Libraries, func(l wireLibrary) bool { return l.ID == id })
		if i < 0 || m.Libraries[i].Group != gid {
			t.Errorf("library %s missing or not in group %s: %+v", id, gid, m.Libraries)
		}
	}
	if len(m.Groups) != 1 || m.Groups[0].ID != gid || m.Groups[0].Name != "Veille" {
		t.Errorf("groups = %+v", m.Groups)
	}

	e.addLabelled("b3", "zig")
	e.rd.advance(time.Minute)
	e.poll()
	wantLibrary(t, e.kobo.sync(), gid+":zig", docID("readeck", "b3"))
}

// A device that has not been updated reads the manifest with its old schema:
// the new data only adds keys.
func TestE2E_ManifestAdditiveOnly(t *testing.T) {
	e := newEnv(t)
	e.addLabelled("b1", "go")
	e.createLabelGroup()
	e.poll()
	_, raw := e.kobo.post()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	keys := func(v any) []string {
		o, _ := v.(map[string]any)
		return slices.Sorted(maps.Keys(o))
	}
	wantKeys := func(what string, v any, old []string, added ...string) {
		t.Helper()
		want := slices.Sorted(slices.Values(append(slices.Clone(old), added...)))
		if got := keys(v); !slices.Equal(got, want) {
			t.Errorf("%s keys = %v, want %v", what, got, want)
		}
	}
	wantKeys("manifest", m, []string{"libraries", "documents", "tokens", "count", "complete"}, "groups", "saves")
	libs, _ := m["libraries"].([]any)
	docs, _ := m["documents"].([]any)
	if len(libs) == 0 || len(docs) == 0 {
		t.Fatalf("libraries %d, documents %d", len(libs), len(docs))
	}
	for _, l := range libs {
		wantKeys("library", l, []string{"id", "name", "sources", "labels", "status", "sort"}, "group")
	}
	for _, d := range docs {
		wantKeys("document", d, []string{"id", "source", "title", "site", "lang", "description", "authors", "labels",
			"added_at", "file", "file_size", "state", "ranks"}, "series", "series_index")
	}
}
