package web_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/adapters/files"
	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// noDRM fulfills any ACSM as Dune.epub and finds no DRM in any file.
type noDRM struct{}

func (noDRM) Fulfill(_ context.Context, _, outDir string) (string, error) {
	book := filepath.Join(outDir, "Dune.epub")
	return book, os.WriteFile(book, []byte("book"), 0o600)
}
func (noDRM) Strip(context.Context, string, string) (bool, error) { return false, nil }

type fakeShelf struct {
	libsErr, err error
	uploads      []string
	hook         func(path string)
}

func (s *fakeShelf) Libraries(context.Context, reading.UserID) ([]importing.Library, error) {
	return []importing.Library{{ID: 1, Name: "Livres"}}, s.libsErr
}

func (s *fakeShelf) Upload(_ context.Context, _ reading.UserID, _ importing.LibraryID, name, path string) error {
	if s.hook != nil {
		s.hook(path)
	}
	if s.err != nil {
		return s.err
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	s.uploads = append(s.uploads, name)
	return nil
}

func importHarness(t *testing.T) (*harness, *fakeShelf, *importing.Service) {
	t.Helper()
	shelf := &fakeShelf{}
	imp := importing.NewService(noDRM{}, shelf, files.NewImports(t.TempDir()))
	h := newHarnessWith(t, imp)
	h.login()
	return h, shelf, imp
}

func (h *harness) upload(name string, body io.Reader) result {
	h.t.Helper()
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := mw.WriteField("library", "1")
		if err == nil {
			var part io.Writer
			if part, err = mw.CreateFormFile("file", name); err == nil {
				_, err = io.Copy(part, body)
			}
		}
		if err == nil {
			err = mw.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	req, err := http.NewRequest(http.MethodPost, h.ui.URL+"/web/import", pr)
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return h.send(req)
}

func TestImport_NotAvailable(t *testing.T) {
	h := loggedIn(t)
	wantStatus(t, h.get("/web/import"), http.StatusNotFound)
	if home := h.get("/web/"); strings.Contains(home.body, "Importer un livre") {
		t.Error("home links to the import page")
	}
}

func TestImport_BookOrbitUnreachable(t *testing.T) {
	h, shelf, imp := importHarness(t)
	shelf.err = errors.New("HTTP 502")
	h.upload("Dune.epub", strings.NewReader("book"))
	if pend, _ := imp.Pending("alice"); len(pend) != 1 {
		t.Fatalf("pending = %v", pend)
	}
	shelf.libsErr = errors.New("connection refused")
	page := h.get("/web/import")
	wantStatus(t, page, http.StatusOK)
	wantBody(t, page, "BookOrbit est injoignable : connection refused", "Dune.epub", `type="submit" disabled`)
}

func TestImport_Success(t *testing.T) {
	h, shelf, _ := importHarness(t)
	// In the top navigation, current on the import page and not on the collections page.
	home := h.get("/web/")
	wantBody(t, home, `<a href="/web/import">Importer un livre</a>`, `<a href="/web/" aria-current="page">Collections</a>`)
	page := h.get("/web/import")
	wantStatus(t, page, http.StatusOK)
	wantBody(t, page, `<a href="/web/import" aria-current="page">Importer un livre</a>`, `<a href="/web/">Collections</a>`)
	wantBody(t, page, `<option value="1">Livres</option>`, `enctype="multipart/form-data"`)

	r := h.upload("Dune.epub", strings.NewReader("book"))
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, "« Dune.epub » ajouté à « Livres ».")
	if len(shelf.uploads) != 1 || shelf.uploads[0] != "Dune.epub" {
		t.Errorf("uploads = %v", shelf.uploads)
	}
}

func TestImport_TooLarge(t *testing.T) {
	h, shelf, _ := importHarness(t)
	r := h.upload("Dune.epub", io.LimitReader(zeros{}, 200<<20+1))
	wantStatus(t, r, http.StatusRequestEntityTooLarge)
	wantBody(t, r, "Fichier trop gros (200 Mo maximum)")
	if len(shelf.uploads) != 0 {
		t.Errorf("uploads = %v", shelf.uploads)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestImport_StepFailureKept(t *testing.T) {
	h, shelf, imp := importHarness(t)
	shelf.err = errors.New("HTTP 502")
	r := h.upload("Dune.epub", strings.NewReader("book"))
	wantStatus(t, r, http.StatusBadGateway)
	wantBody(t, r, "Envoi à BookOrbit", "HTTP 502", "Le fichier protégé est conservé : tu peux réessayer depuis la page d&#39;import.")

	pend, err := imp.Pending("alice")
	if err != nil || len(pend) != 1 {
		t.Fatalf("pending = %v, %v", pend, err)
	}
	id := string(pend[0].ID)
	wantBody(t, h.get("/web/import"), "Dune.epub", "HTTP 502", `action="/web/import/`+id+`/retry"`, `href="/web/import/`+id+`/delete"`)

	shelf.err = nil
	wantBody(t, h.post("/web/import/"+id+"/retry", nil), "« Dune.epub » ajouté à « Livres ».")
	if pend, _ := imp.Pending("alice"); len(pend) != 0 {
		t.Errorf("still pending: %v", pend)
	}
}

func TestImport_Delete(t *testing.T) {
	h, shelf, imp := importHarness(t)
	shelf.err = errors.New("down")
	h.upload("Dune.epub", strings.NewReader("book"))
	pend, _ := imp.Pending("alice")
	id := string(pend[0].ID)
	confirm := h.get("/web/import/" + id + "/delete")
	wantStatus(t, confirm, http.StatusOK)
	wantBody(t, confirm, "Supprimer « Dune.epub »")
	wantRedirect(t, h.post("/web/import/"+id+"/delete", nil), http.StatusSeeOther, "/web/import")
	if pend, _ := imp.Pending("alice"); len(pend) != 0 {
		t.Errorf("still pending: %v", pend)
	}
}

func TestImport_RetryOtherUsersID(t *testing.T) {
	h, shelf, imp := importHarness(t)
	shelf.err = errors.New("down")
	_, _ = imp.Import(t.Context(), "bob", "Dune.epub", 1, bytes.NewReader([]byte("book")))
	pend, _ := imp.Pending("bob")
	if len(pend) != 1 {
		t.Fatalf("bob's pending = %v", pend)
	}
	id := string(pend[0].ID)
	shelf.err = nil
	wantStatus(t, h.post("/web/import/"+id+"/retry", nil), http.StatusNotFound)
	wantStatus(t, h.get("/web/import/"+id+"/delete"), http.StatusNotFound)
	wantStatus(t, h.post("/web/import/"+id+"/delete", nil), http.StatusNotFound)
	if pend, _ := imp.Pending("bob"); len(pend) != 1 || len(shelf.uploads) != 0 {
		t.Errorf("bob's pending = %v, uploads = %v", pend, shelf.uploads)
	}
}

func TestImport_UploadedButNotCleaned(t *testing.T) {
	h, shelf, _ := importHarness(t)
	// A read-only user directory: the import directory cannot be removed after the upload.
	shelf.hook = func(path string) {
		userDir := filepath.Dir(filepath.Dir(path))
		if err := os.Chmod(userDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(userDir, 0o700) })
	}
	r := h.upload("Dune.epub", strings.NewReader("book"))
	wantStatus(t, r, http.StatusInternalServerError)
	wantBody(t, r, "« Dune.epub » a été envoyé à BookOrbit", "sans le réessayer")
	if strings.Contains(r.body, "tu peux réessayer") || len(shelf.uploads) != 1 {
		t.Errorf("uploads = %v\n%s", shelf.uploads, r.body)
	}
}

func TestImport_ACSMNamesTheBook(t *testing.T) {
	h, shelf, _ := importHarness(t)
	r := h.upload("URLLink.acsm", strings.NewReader("acsm"))
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, "« Dune.epub » ajouté à « Livres ».")
	if len(shelf.uploads) != 1 || shelf.uploads[0] != "Dune.epub" {
		t.Errorf("uploads = %v", shelf.uploads)
	}
}
