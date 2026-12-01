package importing

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

type fakeStore struct {
	t       *testing.T
	mu      sync.Mutex
	dirs    map[PendingID]string
	saved   map[PendingID]Pending
	creates int
}

func newFakeStore(t *testing.T) *fakeStore {
	return &fakeStore{t: t, dirs: map[PendingID]string{}, saved: map[PendingID]Pending{}}
}

func (f *fakeStore) Create(reading.UserID) (PendingID, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates++
	id := PendingID(string(rune('a' + f.creates)))
	dir := filepath.Join(f.t.TempDir(), string(id))
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", "", err
	}
	f.dirs[id] = dir
	return id, dir, nil
}

func (f *fakeStore) Save(_ reading.UserID, p Pending) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved[p.ID] = p
	return nil
}

func (f *fakeStore) List(reading.UserID) ([]Pending, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Pending
	for _, p := range f.saved {
		out = append(out, p)
	}
	return out, nil
}

func (f *fakeStore) Get(_ reading.UserID, id PendingID) (Pending, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.saved[id]
	if !ok {
		return Pending{}, "", ErrNotFound
	}
	return p, f.dirs[id], nil
}

func (f *fakeStore) Delete(_ reading.UserID, id PendingID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.dirs[id]; !ok {
		return ErrNotFound
	}
	delete(f.dirs, id)
	delete(f.saved, id)
	return nil
}

type fakeDRM struct {
	calls       []string
	fulfills    int
	fulfillErr  error
	strip       bool
	fulfillHook func()
}

func (d *fakeDRM) Fulfill(_ context.Context, acsm, outDir string) (string, error) {
	d.calls = append(d.calls, "fulfill")
	d.fulfills++
	if d.fulfillHook != nil {
		d.fulfillHook()
	}
	if d.fulfillErr != nil {
		return "", d.fulfillErr
	}
	book := filepath.Join(outDir, "Title.epub")
	return book, os.WriteFile(book, []byte("protected"), 0o644)
}

func (d *fakeDRM) Strip(_ context.Context, in, out string) (bool, error) {
	d.calls = append(d.calls, "strip")
	if !d.strip {
		return false, nil
	}
	return true, os.WriteFile(out, []byte("free"), 0o644)
}

type upload struct{ name, content string }

type fakeShelf struct {
	uploads []upload
	err     error
	hook    func()
}

func (s *fakeShelf) Libraries(context.Context, reading.UserID) ([]Library, error) {
	return []Library{{ID: 1, Name: "main"}}, nil
}

func (s *fakeShelf) Upload(_ context.Context, _ reading.UserID, _ LibraryID, name, path string) error {
	if s.hook != nil {
		s.hook()
	}
	if s.err != nil {
		return s.err
	}
	b, err := os.ReadFile(path)
	s.uploads = append(s.uploads, upload{name, string(b)})
	return err
}

func TestImport_ACSM(t *testing.T) {
	store, drm, shelf := newFakeStore(t), &fakeDRM{strip: true}, &fakeShelf{}
	svc := NewService(drm, shelf, store)
	if err := svc.Import(t.Context(), "u", "../x/book.acsm", 1, strings.NewReader("acsm")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(drm.calls, ","); got != "fulfill,strip" {
		t.Errorf("calls = %s", got)
	}
	if len(shelf.uploads) != 1 || shelf.uploads[0] != (upload{"Title.epub", "free"}) {
		t.Errorf("uploads = %v", shelf.uploads)
	}
	if len(store.saved) != 0 || len(store.dirs) != 0 {
		t.Errorf("store not empty: %v %v", store.saved, store.dirs)
	}
}

func TestImport_EPUBUnprotected(t *testing.T) {
	store, drm, shelf := newFakeStore(t), &fakeDRM{}, &fakeShelf{}
	svc := NewService(drm, shelf, store)
	if err := svc.Import(t.Context(), "u", "a.EPUB", 1, strings.NewReader("raw")); err != nil {
		t.Fatal(err)
	}
	if drm.fulfills != 0 || len(shelf.uploads) != 1 || shelf.uploads[0] != (upload{"a.EPUB", "raw"}) {
		t.Errorf("fulfills=%d uploads=%v", drm.fulfills, shelf.uploads)
	}
}

func TestImport_Unsupported(t *testing.T) {
	store := newFakeStore(t)
	svc := NewService(&fakeDRM{}, &fakeShelf{}, store)
	if err := svc.Import(t.Context(), "u", "x.mobi", 1, strings.NewReader("")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v", err)
	}
	if store.creates != 0 {
		t.Error("store.Create called")
	}
}

func TestImport_FulfillFails(t *testing.T) {
	store, drm := newFakeStore(t), &fakeDRM{fulfillErr: errors.New("boom")}
	svc := NewService(drm, &fakeShelf{}, store)
	err := svc.Import(t.Context(), "u", "a.acsm", 1, strings.NewReader("x"))
	var se *StepError
	if !errors.As(err, &se) || se.Step != StepFulfill || se.Kept {
		t.Fatalf("err = %v", err)
	}
	if len(store.saved) != 0 || len(store.dirs) != 0 {
		t.Error("store not empty")
	}
}

func TestImport_UploadFailsThenRetry(t *testing.T) {
	store, drm, shelf := newFakeStore(t), &fakeDRM{strip: true}, &fakeShelf{err: errors.New("down")}
	svc := NewService(drm, shelf, store)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	err := svc.Import(t.Context(), "u", "a.acsm", 7, strings.NewReader("x"))
	var se *StepError
	if !errors.As(err, &se) || se.Step != StepUpload || !se.Kept {
		t.Fatalf("err = %v", err)
	}
	pend, _ := svc.Pending("u")
	if len(pend) != 1 || pend[0].Err != "down" || pend[0].File != "Title.epub" || pend[0].Library != 7 || !pend[0].Created.Equal(now) {
		t.Fatalf("pending = %+v", pend)
	}

	shelf.err = nil
	if err := svc.Retry(t.Context(), "u", pend[0].ID); err != nil {
		t.Fatal(err)
	}
	if drm.fulfills != 1 || len(shelf.uploads) != 1 || len(store.saved) != 0 {
		t.Errorf("fulfills=%d uploads=%v saved=%v", drm.fulfills, shelf.uploads, store.saved)
	}
	if err := svc.Retry(t.Context(), "u", pend[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second retry = %v", err)
	}
}

func TestImport_Serialized(t *testing.T) {
	drm, shelf := &fakeDRM{}, &fakeShelf{}
	svc := NewService(drm, shelf, newFakeStore(t))
	inUpload, release := make(chan struct{}), make(chan struct{})
	reachedFulfill := make(chan struct{})
	first := true
	shelf.hook = func() {
		if first {
			first = false
			close(inUpload)
			<-release
		}
	}
	drm.fulfillHook = func() {
		if drm.fulfills == 2 {
			close(reachedFulfill)
		}
	}

	errs := make(chan error, 2)
	go func() { errs <- svc.Import(t.Context(), "u", "a.acsm", 1, strings.NewReader("x")) }()
	<-inUpload
	go func() { errs <- svc.Import(t.Context(), "u", "b.acsm", 1, strings.NewReader("x")) }()
	select {
	case <-reachedFulfill:
		t.Fatal("second import started while first was uploading")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}
