package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

type problemKey struct {
	field   string
	problem hub.Problem
}

// problemMessages are full sentences: they show next to a field, and lowercased
// after "La collection « X » est invalide : " for another collection or group.
var problemMessages = map[problemKey]string{
	{"id", hub.ProblemRequired}:           "Son identifiant manque.",
	{"id", hub.ProblemInvalid}:            "Son identifiant est invalide.",
	{"id", hub.ProblemDuplicate}:          "Son identifiant est déjà utilisé.",
	{"name", hub.ProblemRequired}:         "Le nom est obligatoire.",
	{"name", hub.ProblemInvalid}:          "Le nom ne peut contenir ni « / » ni caractère de contrôle, ni être « . » ou « .. ».",
	{"name", hub.ProblemDuplicate}:        "Une autre collection porte déjà ce nom.",
	{"sources", hub.ProblemRequired}:      "Au moins une source est obligatoire.",
	{"sources", hub.ProblemUnknownSource}: "Une source n'est plus configurée.",
	{"status", hub.ProblemInvalid}:        "Choisissez au moins un statut.",
	{"sort", hub.ProblemTooMany}:          "Deux clés de tri au plus.",
	{"sort", hub.ProblemNotPrimary}:       "Aléatoire ne peut être qu'en clé principale.",
	{"sort", hub.ProblemInvalid}:          "Le champ de tri est inconnu.",
	{"max", hub.ProblemNegative}:          "Le maximum ne peut pas être négatif.",
	{"group", hub.ProblemInvalid}:         "Ce groupe n'existe plus.",
	{"repeat", hub.ProblemInvalid}:        "Le critère de répétition est inconnu.",
}

func problemMessage(field string, problem hub.Problem) string {
	if m, ok := problemMessages[problemKey{field, problem}]; ok {
		return m
	}
	return field + ": " + problem.String()
}

// fieldProblem puts the message of (field, problem) in errs when field is one
// of the form's fields, or returns it, for the top of the form.
func fieldProblem(errs map[string]string, field string, problem hub.Problem, fields ...string) (formError string) {
	if slices.Contains(fields, field) {
		errs[field] = problemMessage(field, problem)
		return ""
	}
	return problemMessage(field, problem)
}

type sourceOption struct {
	Name           string
	Checked, Stale bool // Stale: no longer configured
}

// statusOptions are the status checkboxes, in the order the form shows them.
var statusOptions = []struct {
	filter       hub.StatusFilter
	value, label string
}{{hub.Unread, "unread", "Non lus"}, {hub.Reading, "reading", "En cours"}, {hub.Read, "read", "Lus"}}

type statusOption struct {
	Value, Label string
	Checked      bool
}

// statusText summarises a status set: « toutes », « pas encore lues » or the statuses kept.
func statusText(f hub.StatusFilter) string {
	if f == hub.AllStatuses {
		return "tous"
	}
	var labels []string
	for _, o := range statusOptions {
		if f&o.filter != 0 {
			labels = append(labels, strings.ToLower(o.label))
		}
	}
	return strings.Join(labels, ", ")
}

func statusChoices(f hub.StatusFilter) []statusOption {
	var opts []statusOption
	for _, o := range statusOptions {
		opts = append(opts, statusOption{Value: o.value, Label: o.label, Checked: f&o.filter != 0})
	}
	return opts
}

// filterForm holds the fields shared by the collection form and the group's template.
type filterForm struct {
	Labels, ExcludedLabels, Authors, Series, ExcludedSeries, Sort1, Sort2, Max string
	Sort1Desc, Sort2Desc                                                       bool
	Status                                                                     []statusOption
	Sources                                                                    []sourceOption
	Errors                                                                     map[string]string // by field
	Suggestions                                                                hub.Suggestions   // what the text fields complete
}

// suggest returns what the filters complete; none if they cannot be read, as
// the form works without them.
func (s *server) suggest(r *http.Request, user reading.UserID) hub.Suggestions {
	sg, err := s.manage.Suggestions(r.Context(), user)
	if err != nil {
		s.log.Error("suggestions", "path", r.URL.Path, "err", err)
	}
	return sg
}

type libraryForm struct {
	page
	filterForm
	ID        hub.LibraryID // empty for a new one
	Name      string
	Group     hub.GroupID
	Groups    []hub.Group // the options of Group
	FormError string
	Other     hub.LibraryID // the collection FormError is about
}

// sourceOptions lists the configured sources, then the checked ones no longer configured.
func sourceOptions(configured, checked []string) []sourceOption {
	var opts []sourceOption
	for _, src := range configured {
		opts = append(opts, sourceOption{Name: src, Checked: slices.Contains(checked, src)})
	}
	for _, src := range checked {
		if !slices.Contains(configured, src) && !slices.ContainsFunc(opts, func(o sourceOption) bool { return o.Name == src }) {
			opts = append(opts, sourceOption{Name: src, Checked: true, Stale: true})
		}
	}
	return opts
}

func filtersFromLibrary(lib hub.Library, configured []string) filterForm {
	f := filterForm{Labels: strings.Join(lib.Labels, ", "), ExcludedLabels: strings.Join(lib.ExcludedLabels, ", "),
		Authors: strings.Join(lib.Authors, ", "), Series: strings.Join(lib.Series, ", "),
		ExcludedSeries: strings.Join(lib.ExcludedSeries, ", "),
		Status:         statusChoices(lib.Status), Max: strconv.Itoa(lib.Max), Sources: sourceOptions(configured, lib.Sources)}
	if len(lib.Sort) > 0 {
		f.Sort1, f.Sort1Desc = string(lib.Sort[0].Field), lib.Sort[0].Desc
	}
	if len(lib.Sort) > 1 {
		f.Sort2, f.Sort2Desc = string(lib.Sort[1].Field), lib.Sort[1].Desc
	}
	return f
}

// parseFilters reads the posted filter fields and returns the library holding
// them (without ID or name), or false with f.Errors set for what the domain
// cannot be handed.
func parseFilters(r *http.Request, configured []string) (hub.Library, filterForm, bool) {
	_ = r.ParseForm() // a malformed body leaves the fields empty: the domain rejects them
	sources := r.PostForm["sources"]
	f := filterForm{Labels: r.PostFormValue("labels"), ExcludedLabels: r.PostFormValue("excluded_labels"),
		Authors: r.PostFormValue("authors"), Series: r.PostFormValue("series"),
		ExcludedSeries: r.PostFormValue("excluded_series"),
		Max:            strings.TrimSpace(r.PostFormValue("max")),
		Sort1:          r.PostFormValue("sort1_field"), Sort1Desc: r.PostFormValue("sort1_desc") != "",
		Sort2: r.PostFormValue("sort2_field"), Sort2Desc: r.PostFormValue("sort2_desc") != "",
		Sources: sourceOptions(configured, sources), Errors: map[string]string{}}
	lib := hub.Library{Sources: sources, Labels: splitLabels(f.Labels), ExcludedLabels: splitLabels(f.ExcludedLabels),
		Authors: splitLabels(f.Authors), Series: splitLabels(f.Series), ExcludedSeries: splitLabels(f.ExcludedSeries)}
	for _, o := range statusOptions { // none or unknown values: the domain rejects the empty set
		if slices.Contains(r.PostForm["status"], o.value) {
			lib.Status |= o.filter
		}
	}
	f.Status = statusChoices(lib.Status)
	for _, k := range []hub.SortKey{{Field: hub.SortField(f.Sort1), Desc: f.Sort1Desc}, {Field: hub.SortField(f.Sort2), Desc: f.Sort2Desc}} {
		if k.Field != "" {
			lib.Sort = append(lib.Sort, k)
		}
	}
	max, err := strconv.Atoi(f.Max)
	if err != nil {
		f.Errors["max"] = "Un nombre entier est attendu."
	}
	lib.Max = max
	return lib, f, len(f.Errors) == 0
}

// parseLibraryForm reads the posted form into f and returns the library, or
// false with f.Errors set for what the domain cannot be handed.
func parseLibraryForm(r *http.Request, f *libraryForm, configured []string) (hub.Library, bool) {
	lib, ff, ok := parseFilters(r, configured)
	*f = libraryForm{ID: f.ID, Name: r.PostFormValue("name"), Group: hub.GroupID(r.PostFormValue("group")), Groups: f.Groups, filterForm: ff}
	lib.ID, lib.Name, lib.Group = f.ID, f.Name, f.Group
	return lib, ok
}

// handleLibraryForm shows (GET) or saves (POST) a new collection, or the one
// of ID {id}.
func (s *server) handleLibraryForm(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	id := hub.LibraryID(r.PathValue("id"))
	configured := s.manage.Sources(user)
	groups, err := s.manage.Groups(r.Context(), user)
	if err != nil {
		s.fail(w, r, "groups", err)
		return
	}
	groups = byName(groups)
	f := libraryForm{ID: id, Groups: groups, filterForm: filtersFromLibrary(hub.Library{Status: hub.NotRead, Sort: []hub.SortKey{{Field: hub.SortAdded}}}, configured)}
	if id != "" {
		lib, err := s.manage.Library(r.Context(), user, id)
		if errors.Is(err, hub.ErrNotFound) {
			s.notFound(w, r, user)
			return
		} else if err != nil {
			s.fail(w, r, "library", err)
			return
		}
		f = libraryForm{ID: lib.ID, Name: lib.Name, Group: lib.Group, Groups: groups, filterForm: filtersFromLibrary(lib, configured)}
	}
	title := "Créer une collection"
	if id != "" {
		title = "Modifier « " + f.Name + " »"
	}
	if r.Method != http.MethodPost {
		f.page = page{User: user, Title: title}
		f.Suggestions = s.suggest(r, user)
		s.render(w, r, http.StatusOK, "library_form", f)
		return
	}

	lib, ok := parseLibraryForm(r, &f, configured)
	f.page = page{User: user, Title: title}
	if !ok {
		f.Suggestions = s.suggest(r, user)
		s.render(w, r, http.StatusUnprocessableEntity, "library_form", f)
		return
	}
	if id == "" {
		lib.ID, err = s.manage.CreateLibrary(r.Context(), user, lib)
	} else {
		err = s.manage.UpdateLibrary(r.Context(), user, lib)
	}
	var libErr *hub.LibraryError
	switch {
	case errors.As(err, &libErr):
		if err := s.explain(r, user, id, libErr, &f); err != nil {
			s.fail(w, r, "library error", err)
			return
		}
		f.Suggestions = s.suggest(r, user)
		s.render(w, r, http.StatusUnprocessableEntity, "library_form", f)
	case errors.Is(err, hub.ErrNotFound):
		s.notFound(w, r, user)
	case err != nil:
		s.fail(w, r, "save library", err)
	default:
		msg := "library created"
		if id != "" {
			msg = "library updated"
		}
		s.log.Info(msg, "user", user, "library", lib.ID, "name", lib.Name)
		http.Redirect(w, r, "/web/", http.StatusSeeOther)
	}
}

// explain puts e on f: next to its field when it is about the collection being
// saved (id, or a new one's generated ID), as a form-level message naming the
// other collection otherwise. The stored list was valid, so a duplicate name
// always involves the collection being saved, even when reported on another.
func (s *server) explain(r *http.Request, user reading.UserID, id hub.LibraryID, e *hub.LibraryError, f *libraryForm) error {
	if e.ID != id && (e.Field != "name" || e.Problem != hub.ProblemDuplicate) {
		other, err := s.manage.Library(r.Context(), user, e.ID)
		switch {
		case errors.Is(err, hub.ErrNotFound) && id == "":
			// the new collection's generated ID: its own error
		case err != nil:
			return err
		default:
			f.FormError, f.Other = otherInvalid("La collection", other.Name, e.Field, e.Problem), other.ID
			return nil
		}
	}
	f.FormError = fieldProblem(f.Errors, e.Field, e.Problem, "name", "group", "sources", "status", "sort", "max")
	return nil
}

// otherInvalid tells that a problem with field of another collection or group
// than the one acted on (what: "La collection" or "Le groupe") blocks the change.
func otherInvalid(what, name, field string, problem hub.Problem) string {
	msg := problemMessage(field, problem)
	first, size := utf8.DecodeRuneInString(msg)
	return what + " « " + name + " » est invalide : " + string(unicode.ToLower(first)) + msg[size:]
}

// handleLivePreview renders the documents of the collection the form posts, or the errors saving it would meet, saving nothing: the form's
// live preview.
func (s *server) handleLivePreview(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	id := hub.LibraryID(r.PathValue("id"))
	f := libraryForm{ID: id}
	lib, ok := parseLibraryForm(r, &f, s.manage.Sources(user))
	if ok {
		var libErr *hub.LibraryError
		switch err := s.manage.CheckLibrary(r.Context(), user, lib); {
		case errors.As(err, &libErr):
			if err := s.explain(r, user, id, libErr, &f); err != nil {
				s.fail(w, r, "library error", err)
				return
			}
		case errors.Is(err, hub.ErrNotFound):
			s.notFound(w, r, user)
			return
		case err != nil:
			s.fail(w, r, "check library", err)
			return
		}
	}
	data := struct {
		Library hub.Library
		hub.LibraryPreview
		Errors    map[string]string
		FormError string
	}{Library: lib, Errors: f.Errors, FormError: f.FormError}
	if len(f.Errors) > 0 || f.FormError != "" {
		s.renderPart(w, r, http.StatusUnprocessableEntity, "library_form", "live", data)
		return
	}
	var err error
	if data.LibraryPreview, err = s.manage.Preview(r.Context(), user, lib); err != nil {
		s.fail(w, r, "library preview", err)
		return
	}
	s.renderPart(w, r, http.StatusOK, "library_form", "live", data)
}

// handleDeleteLibrary shows the confirmation on GET and deletes on POST.
func (s *server) handleDeleteLibrary(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	lib, err := s.manage.Library(r.Context(), user, hub.LibraryID(r.PathValue("id")))
	if errors.Is(err, hub.ErrNotFound) {
		s.notFound(w, r, user)
		return
	} else if err != nil {
		s.fail(w, r, "library", err)
		return
	}
	data := struct {
		page
		Name, Error, OtherURL string
	}{page: page{User: user, Title: "Supprimer une collection"}, Name: lib.Name}
	if r.Method != http.MethodPost {
		s.render(w, r, http.StatusOK, "library_delete", data)
		return
	}
	switch err := s.manage.DeleteLibrary(r.Context(), user, lib.ID); {
	case err == nil:
		s.log.Info("library deleted", "user", user, "library", lib.ID, "name", lib.Name)
		http.Redirect(w, r, "/web/", http.StatusSeeOther)
	case errors.Is(err, hub.ErrNotFound):
		s.notFound(w, r, user)
	default:
		// Another stored collection is invalid: a source left the configuration.
		if data.Error, data.OtherURL, err = s.blocker(r, user, err); err != nil {
			s.fail(w, r, "delete library", err)
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, "library_delete", data)
	}
}

// splitLabels parses a comma-separated list: trimmed, empties dropped.
func splitLabels(s string) []string {
	var out []string
	for l := range strings.SplitSeq(s, ",") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
