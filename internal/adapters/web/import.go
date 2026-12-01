package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const maxUpload = 200 << 20

var stepNames = map[importing.Step]string{
	importing.StepFulfill: "Téléchargement depuis la librairie",
	importing.StepStrip:   "Retrait de la DRM",
	importing.StepUpload:  "Envoi à BookOrbit",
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
			s.notFound(w, user)
			return
		}
		h(w, r, user)
	}
}

func (s *server) handleImportPage(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	libs, err := s.imp.Libraries(r.Context(), user)
	if errors.Is(err, hub.ErrNotConfigured) {
		s.notFound(w, user)
		return
	}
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
	s.render(w, http.StatusOK, "import", struct {
		page
		Libraries []importing.Library
		LibErr    string
		Pending   []importing.Pending
	}{page{User: user, Title: "Importer un livre"}, libs, libErr, pending})
}

func (s *server) handleImport(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(1 << 20); err != nil { // beyond 1 MB, parts go to temporary files
		if mbe := new(http.MaxBytesError); errors.As(err, &mbe) {
			s.importMessage(w, user, http.StatusRequestEntityTooLarge, "Fichier trop gros (200 Mo maximum)")
			return
		}
		s.importMessage(w, user, http.StatusBadRequest, "Formulaire invalide : "+err.Error())
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	file, header, err := r.FormFile("file")
	if err != nil {
		s.importMessage(w, user, http.StatusBadRequest, "Aucun fichier reçu.")
		return
	}
	defer func() { _ = file.Close() }()
	id, _ := strconv.ParseInt(r.FormValue("library"), 10, 64)
	libs, err := s.imp.Libraries(r.Context(), user)
	if errors.Is(err, hub.ErrNotConfigured) {
		s.notFound(w, user)
		return
	} else if err != nil {
		s.importMessage(w, user, http.StatusBadGateway, "BookOrbit est injoignable : "+err.Error())
		return
	}
	i := slices.IndexFunc(libs, func(l importing.Library) bool { return l.ID == importing.LibraryID(id) })
	if i < 0 {
		s.importMessage(w, user, http.StatusUnprocessableEntity, "Bibliothèque inconnue.")
		return
	}
	// Not cancelled with the request: an interrupted fulfillment may burn the loan.
	err = s.imp.Import(context.WithoutCancel(r.Context()), user, header.Filename, libs[i].ID, file)
	s.importResult(w, r, user, header.Filename, libs[i].Name, err)
}

func (s *server) handleRetryImport(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	p, ok := s.pendingImport(w, r, user)
	if !ok {
		return
	}
	libName := strconv.FormatInt(int64(p.Library), 10)
	if libs, err := s.imp.Libraries(r.Context(), user); err == nil {
		if i := slices.IndexFunc(libs, func(l importing.Library) bool { return l.ID == p.Library }); i >= 0 {
			libName = libs[i].Name
		}
	}
	err := s.imp.Retry(context.WithoutCancel(r.Context()), user, p.ID)
	s.importResult(w, r, user, p.Name, libName, err)
}

// handleDeleteImport shows the confirmation on GET and discards on POST.
func (s *server) handleDeleteImport(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	p, ok := s.pendingImport(w, r, user)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		s.render(w, http.StatusOK, "import_delete", struct {
			page
			Name string
		}{page{User: user, Title: "Supprimer un import"}, p.Name})
		return
	}
	switch err := s.imp.Discard(user, p.ID); {
	case err == nil:
		s.log.Info("pending import deleted", "user", user, "import", p.ID, "name", p.Name)
		http.Redirect(w, r, "/web/import", http.StatusSeeOther)
	case errors.Is(err, importing.ErrNotFound):
		s.notFound(w, user)
	default:
		s.fail(w, r, "discard import", err)
	}
}

// pendingImport finds the user's pending import named by the path, or answers.
func (s *server) pendingImport(w http.ResponseWriter, r *http.Request, user reading.UserID) (importing.Pending, bool) {
	pending, err := s.imp.Pending(user)
	if err != nil {
		s.fail(w, r, "pending imports", err)
		return importing.Pending{}, false
	}
	id := importing.PendingID(r.PathValue("id"))
	if i := slices.IndexFunc(pending, func(p importing.Pending) bool { return p.ID == id }); i >= 0 {
		return pending[i], true
	}
	s.notFound(w, user)
	return importing.Pending{}, false
}

func (s *server) importResult(w http.ResponseWriter, r *http.Request, user reading.UserID, name, lib string, err error) {
	var se *importing.StepError
	switch {
	case err == nil:
		s.log.Info("book imported", "user", user, "name", name, "library", lib)
		s.render(w, http.StatusOK, "message", page{User: user, Title: "Livre importé", Text: "« " + name + " » ajouté à « " + lib + " »."})
	case errors.Is(err, importing.ErrUnsupported):
		s.importMessage(w, user, http.StatusUnprocessableEntity, "Format non pris en charge : un fichier .acsm, .epub ou .pdf est attendu.")
	case errors.Is(err, importing.ErrNotFound):
		s.notFound(w, user)
	case errors.As(err, &se):
		s.log.Warn("import failed", "user", user, "name", name, "err", err)
		text := stepNames[se.Step] + " : échec. " + se.Err.Error()
		if se.Kept {
			text += " Le fichier protégé est conservé : tu peux réessayer depuis la page d'import."
		}
		s.importMessage(w, user, http.StatusBadGateway, text)
	case strings.Contains(err.Error(), "uploaded"): // the service's "book uploaded, do not retry"
		s.log.Error("import cleanup failed", "user", user, "name", name, "err", err)
		s.importMessage(w, user, http.StatusInternalServerError, "« "+name+" » a été envoyé à BookOrbit, mais l'import en attente n'a pas pu être retiré : supprime-le sans le réessayer.")
	default:
		s.log.Error("import failed", "user", user, "name", name, "err", err, "path", r.URL.Path)
		s.importMessage(w, user, http.StatusInternalServerError, err.Error())
	}
}

func (s *server) importMessage(w http.ResponseWriter, user reading.UserID, status int, text string) {
	s.render(w, status, "message", page{User: user, Title: "Import échoué", Text: text})
}
