package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const maxUpload = 200 << 20

// stepNames maps each import step to the catalog key of its name.
var stepNames = map[importing.Step]string{
	importing.StepFulfill: "import.step.fulfill",
	importing.StepStrip:   "import.step.strip",
	importing.StepUpload:  "import.step.upload",
}

// canImport reports whether user gets the import page: Adobe is configured and
// the user has a BookOrbit.
func (s *server) canImport(user reading.UserID) bool {
	return s.imp != nil && slices.Contains(s.manage.Sources(user), "bookorbit")
}

// importing answers 404 to users without the import page.
func (s *server) importing(h func(http.ResponseWriter, *http.Request, reading.UserID)) func(http.ResponseWriter, *http.Request, reading.UserID) {
	return func(w http.ResponseWriter, r *http.Request, user reading.UserID) {
		if !s.canImport(user) {
			s.notFound(w, r, user)
			return
		}
		h(w, r, user)
	}
}

func (s *server) handleImportPage(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	libs, err := s.imp.Libraries(r.Context(), user)
	var libErr string
	if err != nil {
		s.log.Warn("bookorbit libraries", "user", user, "err", err)
		libErr = err.Error()
	}
	pending, err := s.imp.Pending(user)
	if err != nil {
		s.fail(w, r, "pending imports", err)
		return
	}
	s.render(w, r, http.StatusOK, "import", struct {
		page
		Libraries []importing.Library
		LibErr    string
		Pending   []importing.Pending
	}{page{User: user, Title: s.locale(r).t("import.title"), Import: true}, libs, libErr, pending})
}

func (s *server) handleImport(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	l := s.locale(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(1 << 20); err != nil { // beyond 1 MB, parts go to temporary files
		if mbe := new(http.MaxBytesError); errors.As(err, &mbe) {
			s.importMessage(w, r, user, http.StatusRequestEntityTooLarge, l.t("import.too_large"))
			return
		}
		s.importMessage(w, r, user, http.StatusBadRequest, l.t("import.invalid_form", err.Error()))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	file, header, err := r.FormFile("file")
	if err != nil {
		s.importMessage(w, r, user, http.StatusBadRequest, l.t("import.no_file"))
		return
	}
	defer func() { _ = file.Close() }()
	id, _ := strconv.ParseInt(r.FormValue("library"), 10, 64)
	libs, err := s.imp.Libraries(r.Context(), user)
	if err != nil {
		s.importMessage(w, r, user, http.StatusBadGateway, l.t("import.unreachable", err.Error()))
		return
	}
	i := slices.IndexFunc(libs, func(lib importing.Library) bool { return lib.ID == importing.LibraryID(id) })
	if i < 0 {
		s.importMessage(w, r, user, http.StatusUnprocessableEntity, l.t("import.unknown_library"))
		return
	}
	// Not cancelled with the request: an interrupted fulfillment may burn the loan.
	book, err := s.imp.Import(context.WithoutCancel(r.Context()), user, header.Filename, libs[i].ID, file)
	if book == "" {
		book = header.Filename
	}
	s.importResult(w, r, user, book, libs[i].Name, err)
}

func (s *server) handleRetryImport(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	p, ok := s.pendingImport(w, r, user)
	if !ok {
		return
	}
	libName := strconv.FormatInt(int64(p.Library), 10)
	if libs, err := s.imp.Libraries(r.Context(), user); err == nil {
		if i := slices.IndexFunc(libs, func(lib importing.Library) bool { return lib.ID == p.Library }); i >= 0 {
			libName = libs[i].Name
		}
	}
	book, err := s.imp.Retry(context.WithoutCancel(r.Context()), user, p.ID)
	if book == "" {
		book = p.File
	}
	s.importResult(w, r, user, book, libName, err)
}

// handleDeleteImport shows the confirmation on GET and discards on POST.
func (s *server) handleDeleteImport(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	p, ok := s.pendingImport(w, r, user)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		s.render(w, r, http.StatusOK, "import_delete", struct {
			page
			Name string
		}{page{User: user, Title: s.locale(r).t("import.delete_title"), Import: true}, p.Name})
		return
	}
	switch err := s.imp.Discard(user, p.ID); {
	case err == nil:
		s.log.Info("pending import deleted", "user", user, "import", p.ID, "name", p.Name)
		http.Redirect(w, r, "/web/import", http.StatusSeeOther)
	case errors.Is(err, importing.ErrNotFound):
		s.notFound(w, r, user)
	default:
		s.fail(w, r, "discard import", err)
	}
}

// pendingImport finds the user's pending import named by the path, or answers.
func (s *server) pendingImport(w http.ResponseWriter, r *http.Request, user reading.UserID) (importing.Pending, bool) {
	p, err := s.imp.Get(user, importing.PendingID(r.PathValue("id")))
	switch {
	case err == nil:
		return p, true
	case errors.Is(err, importing.ErrNotFound):
		s.notFound(w, r, user)
	default:
		s.fail(w, r, "pending import", err)
	}
	return importing.Pending{}, false
}

func (s *server) importResult(w http.ResponseWriter, r *http.Request, user reading.UserID, name, lib string, err error) {
	l := s.locale(r)
	var se *importing.StepError
	switch {
	case err == nil:
		s.log.Info("book imported", "user", user, "name", name, "library", lib)
		s.render(w, r, http.StatusOK, "message", page{User: user, Import: true, Title: l.t("import.imported.title"), Text: l.t("import.book_imported", name, lib)})
	case errors.Is(err, importing.ErrUnsupported):
		s.importMessage(w, r, user, http.StatusUnprocessableEntity, l.t("import.unsupported"))
	case errors.Is(err, importing.ErrNotFound):
		s.notFound(w, r, user)
	case errors.As(err, &se):
		s.log.Warn("import failed", "user", user, "name", name, "err", err, "dir", se.Dir)
		if se.Dir != "" {
			s.importMessage(w, r, user, http.StatusInternalServerError, l.t("import.saved_failed", name))
			return
		}
		text := l.t("import.step_failed", l.t(stepNames[se.Step])) + " " + se.Err.Error()
		if se.Kept {
			text += " " + l.t("import.kept")
		}
		s.importMessage(w, r, user, http.StatusBadGateway, text)
	case errors.Is(err, importing.ErrUploaded):
		s.log.Error("import cleanup failed", "user", user, "name", name, "err", err)
		s.importMessage(w, r, user, http.StatusInternalServerError, l.t("import.uploaded_not_cleaned", name))
	default:
		s.fail(w, r, "import", err)
	}
}

func (s *server) importMessage(w http.ResponseWriter, r *http.Request, user reading.UserID, status int, text string) {
	s.render(w, r, status, "message", page{User: user, Import: true, Title: s.locale(r).t("import.failed.title"), Text: text})
}
