package main

// End-to-end scenarios: real JSON through the real HTTP handler, real SQLite and
// file store, the real poller and Readeck client against a fake Readeck.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/adapters/config"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const e2eUser = "gabriel"

type env struct {
	t        *testing.T
	app      *app
	hc       *http.Client // for the fake Readeck
	rd       *fakeReadeck
	api      *httptest.Server
	kobo, x4 *device
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	rd := newFakeReadeck(t)
	tokenFile := filepath.Join(dir, "readeck-token")
	if err := os.WriteFile(tokenFile, []byte(rd.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(dir, "config.json")
	cfgJSON := fmt.Sprintf(`{
		"state_dir": %q,
		"users": [{
			"id": %q,
			"readeck": {"url": %q, "token_file": %q},
			"libraries": [{"id": "unread", "name": "Not read", "sources": ["readeck"],
				"status": "not_read", "sort": [{"field": "added", "desc": true}]}]
		}]
	}`, filepath.Join(dir, "state"), e2eUser, rd.srv.URL, tokenFile)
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
	api := httptest.NewServer(a.handler)
	t.Cleanup(api.Close)
	e := &env{t: t, app: a, hc: &http.Client{Timeout: 5 * time.Second}, rd: rd, api: api}
	e.kobo = e.newDevice("Kobo", "kobo")
	e.x4 = e.newDevice("X4", "crosspoint")
	return e
}

func (e *env) newDevice(name, client string) *device {
	token, _, err := addDevice(e.t.Context(), e.app.store, e2eUser, name, client)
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

// wantPatches checks every PATCH the fake Readeck accepted so far.
func (e *env) wantPatches(want ...map[string]any) {
	e.t.Helper()
	got := e.rd.patchLog()
	if len(want) == 0 && len(got) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		e.t.Fatalf("PATCH bodies = %v, want %v", got, want)
	}
}

func docID(bookmark string) string {
	return string(reading.DocumentIDFor(e2eUser, "readeck", bookmark))
}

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
}

type wireDoc struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	File  string `json:"file"`
	State struct {
		Cycle           int          `json:"cycle"`
		Status          string       `json:"status"`
		Position        wirePosition `json:"position"`
		PositionRev     int64        `json:"position_rev"`
		PositionWriteID string       `json:"position_write_id"`
	} `json:"state"`
}

type wireManifest struct {
	Documents []wireDoc `json:"documents"`
	Count     int       `json:"count"`
	Complete  bool      `json:"complete"`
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
	docs        map[string]*localDoc
}

type localDoc struct {
	file      string
	cycle     int
	status    string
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
	ld := d.local(doc)
	u := wireUpdate{
		ID: randomID(), DocumentID: doc, Cycle: ld.cycle, Kind: "set_position",
		Position: &wirePosition{Format: 1, File: ld.file, Fraction: fraction},
		BaseRev:  ld.baseRev, PrevWriteID: ld.lastWrite,
	}
	d.queue = append(d.queue, u)
	ld.lastWrite, ld.fraction = u.ID, fraction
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

// post sends the queue and returns the checked manifest and its raw body.
func (d *device) post() (wireManifest, []byte) {
	d.e.t.Helper()
	held := map[string]string{}
	for id, ld := range d.docs {
		held[id] = ld.file
	}
	body, _ := json.Marshal(map[string]any{"updates": d.queue, "held": held})
	req, _ := http.NewRequestWithContext(d.e.t.Context(), http.MethodPost, d.e.api.URL+"/api/v1/sync", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+d.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		d.e.t.Fatalf("%s sync: status %d: %s", d.name, resp.StatusCode, raw)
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
			ld.cycle, ld.fraction = md.State.Cycle, 0
		}
		queuedPos := slices.ContainsFunc(d.queue, func(u wireUpdate) bool { return u.DocumentID == md.ID && u.Kind == "set_position" })
		queuedStatus := slices.ContainsFunc(d.queue, func(u wireUpdate) bool { return u.DocumentID == md.ID && u.Kind != "set_position" })
		if !queuedPos {
			ld.fraction, ld.baseRev = md.State.Position.Fraction, md.State.PositionRev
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
	req, _ := http.NewRequestWithContext(d.e.t.Context(), http.MethodGet, d.e.api.URL+"/api/v1/files/"+file, nil)
	req.Header.Set("Authorization", "Bearer "+d.token)
	resp, err := http.DefaultClient.Do(req)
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

func epub(name string) []byte { return []byte("PK\x03\x04 fake epub " + name) }

func TestE2E_ReadeckToDevice(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.poll()

	m, raw := e.kobo.post()
	if !bytes.HasSuffix(bytes.TrimSpace(raw), []byte(`"complete":true}`)) {
		t.Fatalf("complete is not the last key: %s", raw)
	}
	d := wantDoc(t, m, docID("b1"))
	if d.Title != "First" {
		t.Errorf("title = %q", d.Title)
	}
	wantState(t, d, "unread", 0)
	status, body := e.kobo.download(d.File)
	if status != http.StatusOK || !bytes.Equal(body, epub("b1")) {
		t.Fatalf("download = %d %q, want the fake's EPUB", status, body)
	}
	e.wantPatches() // first sight pushes nothing
}

func TestE2E_DeviceToReadeck(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.poll()
	e.kobo.sync()

	e.kobo.setPosition(docID("b1"), 0.5)
	m := e.kobo.sync()
	rev := wantDoc(t, m, docID("b1")).State.PositionRev
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})

	e.rd.advance(time.Minute)
	e.poll() // reads our own push back
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})
	d := wantDoc(t, e.kobo.sync(), docID("b1"))
	wantState(t, d, "reading", 0.5)
	if d.State.PositionRev != rev || d.State.Position.Approximate {
		t.Fatalf("the echo changed the state: %+v", d.State)
	}
}

func TestE2E_ReadOnDevice(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.poll()
	e.kobo.sync()

	e.kobo.markRead(docID("b1"))
	wantNoDoc(t, e.kobo.sync(), docID("b1"))
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 100, "is_archived": true, "read_anchor": ""})
	if b := e.rd.bookmark("b1"); !b.IsArchived || b.ReadProgress != 100 {
		t.Fatalf("bookmark = archived %v at %d", b.IsArchived, b.ReadProgress)
	}
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 100, "is_archived": true, "read_anchor": ""})
	wantNoDoc(t, e.kobo.sync(), docID("b1"))
}

func TestE2E_ArchiveAndUnarchiveInReadeck(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.rd.setProgress("b1", 40) // read on the web before reader-hub sees it
	e.poll()
	d := wantDoc(t, e.kobo.sync(), docID("b1"))
	wantState(t, d, "reading", 0.4)
	cycle := d.State.Cycle

	e.rd.setArchived("b1", true)
	e.poll()
	wantNoDoc(t, e.kobo.sync(), docID("b1"))

	e.rd.setArchived("b1", false)
	e.poll()
	d = wantDoc(t, e.kobo.sync(), docID("b1"))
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
	e.rd.add("b1", "First", epub("b1"))
	e.poll()
	e.rd.setProgress("b1", 100) // "Mark as read" in Readeck's web UI, not archived
	e.poll()
	e.poll()
	e.wantPatches()
	if b := e.rd.bookmark("b1"); b.ReadProgress != 100 {
		t.Fatalf("read_progress = %d, want 100", b.ReadProgress)
	}
	wantState(t, wantDoc(t, e.kobo.sync(), docID("b1")), "reading", 1)
}

func TestE2E_Failures(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.poll()
	e.kobo.sync()
	e.kobo.setPosition(docID("b1"), 0.5)
	e.kobo.sync()

	e.rd.setFail("PATCH /api/bookmarks/b1", true)
	e.pollFails()
	e.wantPatches()
	e.rd.setFail("PATCH /api/bookmarks/b1", false)
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})

	e.rd.setFail("GET /api/bookmarks/b2/article.epub", true)
	e.rd.add("b2", "Second", epub("b2"))
	e.rd.add("b3", "Third", epub("b3"))
	e.pollFails()
	_, retry, err := e.app.store.Cursor(t.Context(), e2eUser, "readeck")
	if err != nil || !slices.Equal(retry, []string{"b2"}) {
		t.Fatalf("retry set = %v, %v; want [b2]", retry, err)
	}
	m := e.kobo.sync()
	wantNoDoc(t, m, docID("b2"))
	wantDoc(t, m, docID("b3"))

	// A later change moves the cursor a minute past b2, out of the overlap:
	// from now on only the retry set brings b2 back.
	e.rd.advance(time.Minute)
	e.rd.setProgress("b3", 10)
	e.pollFails()
	if _, retry, _ := e.app.store.Cursor(t.Context(), e2eUser, "readeck"); !slices.Equal(retry, []string{"b2"}) {
		t.Fatalf("retry set = %v, want [b2]", retry)
	}
	e.rd.setFail("GET /api/bookmarks/b2/article.epub", false)
	e.poll()
	d := wantDoc(t, e.kobo.sync(), docID("b2"))
	if status, body := e.kobo.download(d.File); status != http.StatusOK || !bytes.Equal(body, epub("b2")) {
		t.Fatalf("download = %d %q", status, body)
	}
}

func TestE2E_LostAckEchoRecognised(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.poll()
	e.kobo.sync()
	// 0.496 is pushed as 50: read back as a web gesture, 0.50 would be further
	// and replace the device's exact position with an approximate one.
	e.kobo.setPosition(docID("b1"), 0.496)
	before := wantDoc(t, e.kobo.sync(), docID("b1"))

	e.rd.setLostAck("PATCH /api/bookmarks/b1", true)
	e.pollFails() // Readeck applied the PATCH, reader-hub saw a 500
	e.rd.setLostAck("PATCH /api/bookmarks/b1", false)
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})

	e.poll() // sees 50 come back: our pending push, not a web gesture
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})
	after := wantDoc(t, e.kobo.sync(), docID("b1"))
	if !reflect.DeepEqual(after.State, before.State) {
		t.Fatalf("state changed: %+v, want %+v", after.State, before.State)
	}
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 50, "read_anchor": ""})
}

func TestE2E_DeletedWhileDeviceOffline(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.poll()
	file := wantDoc(t, e.kobo.sync(), docID("b1")).File

	e.kobo.setPosition(docID("b1"), 0.6) // offline: not sent
	e.rd.remove("b1")
	e.poll()
	wantNoDoc(t, e.kobo.sync(), docID("b1"))
	e.poll()
	e.wantPatches()
	if status, _ := e.kobo.download(file); status != http.StatusNotFound {
		t.Fatalf("download of a deleted document: status %d, want 404", status)
	}
}

func TestE2E_LostAnswerResend(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.poll()
	rev := wantDoc(t, e.kobo.sync(), docID("b1")).State.PositionRev

	// Applied twice, the first update would win again as the furthest and bump
	// the revision twice more.
	e.kobo.setPosition(docID("b1"), 0.8)
	e.kobo.setPosition(docID("b1"), 0.2)
	e.kobo.syncLostAnswer()
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 20, "read_anchor": ""})
	d := wantDoc(t, e.kobo.sync(), docID("b1"))
	wantState(t, d, "reading", 0.2)
	if d.State.PositionRev != rev+2 {
		t.Fatalf("position_rev = %d, want %d: the replay was applied", d.State.PositionRev, rev+2)
	}
	e.poll()
	e.wantPatches(map[string]any{"read_progress": 20, "read_anchor": ""})
}

func TestE2E_TwoOfflineDevicesRace(t *testing.T) {
	e := newEnv(t)
	e.rd.add("b1", "First", epub("b1"))
	e.rd.add("b2", "Second", epub("b2"))
	e.poll()
	doc := docID("b1")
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
	doc2 := docID("b2")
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
	e.rd.add("b1", "First", epub("b1"))
	e.poll()
	doc := docID("b1")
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
		e.rd.add(fmt.Sprint("b", i), "Title", epub(fmt.Sprint(i)))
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
