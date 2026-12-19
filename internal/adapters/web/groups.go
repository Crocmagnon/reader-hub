package web

import (
	"cmp"
	"errors"
	"net/http"
	"slices"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

type groupForm struct {
	page
	filterForm             // the template of a repeating group
	ID         hub.GroupID // empty for a new one
	Name       string
	Repeat     string // "none" or a hub.RepeatKey
	FormError  string
	OtherURL   string // the form of the group or collection FormError is about
}

// groupFields are the group form's fields a *hub.GroupError can be shown next to.
var groupFields = []string{"name", "repeat", "sources", "status", "sort", "max"}

// groupView is a group of the home page: its manual collections and how many it generates.
type groupView struct {
	Group     hub.Group
	Manual    []hub.LibraryInfo
	Generated int // how many generated collections it has
}

// handleGroupForm shows (GET) or saves (POST) a new group, or the one of ID {id}.
func (s *server) handleGroupForm(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	l := s.locale(r)
	id := hub.GroupID(r.PathValue("id"))
	configured := s.manage.Sources(user)
	f := groupForm{ID: id, Repeat: "none", filterForm: filtersFromLibrary(l, hub.Library{Status: hub.NotRead, Sort: []hub.SortKey{{Field: hub.SortAdded}}}, configured)}
	title := l.t("group.new")
	if id != "" {
		g, err := s.manage.Group(r.Context(), user, id)
		if errors.Is(err, hub.ErrNotFound) {
			s.notFound(w, r, user)
			return
		} else if err != nil {
			s.fail(w, r, "group", err)
			return
		}
		f.Name, title = g.Name, l.t("group.edit", g.Name)
		if g.Repeat != nil {
			f.Repeat, f.filterForm = string(g.Repeat.By), filtersFromLibrary(l, g.Repeat.Template, configured)
		}
	}
	f.page = page{User: user, Title: title}
	if r.Method != http.MethodPost {
		f.Suggestions = s.suggest(r, user)
		s.render(w, r, http.StatusOK, "group_form", f)
		return
	}

	g, ok := parseGroupForm(l, r, &f, configured)
	if !ok {
		f.Suggestions = s.suggest(r, user)
		s.render(w, r, http.StatusUnprocessableEntity, "group_form", f)
		return
	}
	var err error
	if id == "" {
		g.ID, err = s.manage.CreateGroup(r.Context(), user, g)
	} else {
		err = s.manage.UpdateGroup(r.Context(), user, g)
	}
	if err == nil {
		msg := "group created"
		if id != "" {
			msg = "group updated"
		}
		s.log.Info(msg, "user", user, "group", g.ID, "name", g.Name)
		http.Redirect(w, r, "/web/", http.StatusSeeOther)
		return
	}
	if err := s.explainGroup(r, user, id, err, &f); errors.Is(err, hub.ErrNotFound) {
		s.notFound(w, r, user)
		return
	} else if err != nil {
		s.fail(w, r, "save group", err)
		return
	}
	f.Suggestions = s.suggest(r, user)
	s.render(w, r, http.StatusUnprocessableEntity, "group_form", f)
}

// parseGroupForm reads the posted form into f and returns the group, or false
// with f.Errors set for what the domain cannot be handed.
func parseGroupForm(l *locale, r *http.Request, f *groupForm, configured []string) (hub.Group, bool) {
	tpl, ff, ok := parseFilters(l, r, configured)
	f.filterForm, f.Name, f.Repeat = ff, r.PostFormValue("name"), r.PostFormValue("repeat")
	g := hub.Group{ID: f.ID, Name: f.Name}
	if f.Repeat == "none" {
		clear(f.Errors) // the template is dropped
		return g, true
	}
	g.Repeat = &hub.Repeat{By: hub.RepeatKey(f.Repeat), Template: tpl}
	return g, ok
}

// explainGroup puts err, from saving the group of ID id (empty for a new one),
// on f: next to its field when it is about that group, as a form-level message
// naming the other group or collection otherwise. It returns any other error,
// hub.ErrNotFound when that group is missing.
func (s *server) explainGroup(r *http.Request, user reading.UserID, id hub.GroupID, err error, f *groupForm) error {
	var groupErr *hub.GroupError
	if errors.As(err, &groupErr) && groupErr.ID == id { // a new group's own error has no ID
		f.FormError = fieldProblem(s.locale(r), f.Errors, groupErr.Field, groupErr.Problem, groupFields...)
		return nil
	}
	f.FormError, f.OtherURL, err = s.blocker(r, user, err)
	return err
}

// handleGroupLivePreview renders the collections of the group the form posts, or the errors saving it would meet, saving nothing: the form's
// live preview.
func (s *server) handleGroupLivePreview(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	id := hub.GroupID(r.PathValue("id"))
	f := groupForm{ID: id}
	g, ok := parseGroupForm(s.locale(r), r, &f, s.manage.Sources(user))
	if ok {
		if err := s.manage.CheckGroup(r.Context(), user, g); err != nil {
			if err := s.explainGroup(r, user, id, err, &f); errors.Is(err, hub.ErrNotFound) {
				s.notFound(w, r, user)
				return
			} else if err != nil {
				s.fail(w, r, "check group", err)
				return
			}
		}
	}
	data := struct {
		Collections []hub.CollectionPreview
		Errors      map[string]string
		FormError   string
	}{Errors: f.Errors, FormError: f.FormError}
	if len(f.Errors) > 0 || f.FormError != "" {
		s.renderPart(w, r, http.StatusUnprocessableEntity, "group_form", "group_live", data)
		return
	}
	var err error
	if data.Collections, err = s.manage.PreviewGroup(r.Context(), user, g); err != nil {
		s.fail(w, r, "group preview", err)
		return
	}
	s.renderPart(w, r, http.StatusOK, "group_form", "group_live", data)
}

// blocker describes err, a *hub.GroupError or *hub.LibraryError about a
// stored group or collection other than the one acted on, and returns the URL
// of its form. Any other error is returned, as is hub.ErrNotFound when no
// stored group or collection has the error's ID.
func (s *server) blocker(r *http.Request, user reading.UserID, err error) (msg, link string, _ error) {
	l := s.locale(r)
	var groupErr *hub.GroupError
	var libErr *hub.LibraryError
	switch {
	case errors.As(err, &groupErr):
		g, err := s.manage.Group(r.Context(), user, groupErr.ID)
		if err != nil {
			return "", "", err
		}
		return l.t("problem.other_group", g.Name, lowerFirst(problemMessage(l, groupErr.Field, groupErr.Problem))), "/web/groups/" + string(g.ID), nil
	case errors.As(err, &libErr):
		lib, err := s.manage.Library(r.Context(), user, libErr.ID)
		if err != nil {
			return "", "", err
		}
		return l.t("problem.other_library", lib.Name, lowerFirst(problemMessage(l, libErr.Field, libErr.Problem))), "/web/libraries/" + string(lib.ID), nil
	}
	return "", "", err
}

// handleDeleteGroup shows the confirmation on GET and deletes on POST.
func (s *server) handleDeleteGroup(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	g, err := s.manage.Group(r.Context(), user, hub.GroupID(r.PathValue("id")))
	if errors.Is(err, hub.ErrNotFound) {
		s.notFound(w, r, user)
		return
	} else if err != nil {
		s.fail(w, r, "group", err)
		return
	}
	data := struct {
		page
		Name, Error, OtherURL string
	}{page: page{User: user, Title: s.locale(r).t("group.delete.title")}, Name: g.Name}
	if r.Method != http.MethodPost {
		s.render(w, r, http.StatusOK, "group_delete", data)
		return
	}
	switch err := s.manage.DeleteGroup(r.Context(), user, g.ID); {
	case err == nil:
		s.log.Info("group deleted", "user", user, "group", g.ID, "name", g.Name)
		http.Redirect(w, r, "/web/", http.StatusSeeOther)
	case errors.Is(err, hub.ErrNotFound):
		s.notFound(w, r, user)
	default:
		// Another stored group or collection is invalid: a source left the configuration.
		if data.Error, data.OtherURL, err = s.blocker(r, user, err); err != nil {
			s.fail(w, r, "delete group", err)
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, "group_delete", data)
	}
}

// groupViews sorts libs into the groups' views, and returns the others.
func groupViews(groups []hub.Group, libs []hub.LibraryInfo) ([]groupView, []hub.LibraryInfo) {
	views := make([]groupView, len(groups))
	index := map[hub.GroupID]int{}
	for i, g := range groups {
		views[i].Group, index[g.ID] = g, i
	}
	var lone []hub.LibraryInfo
	for _, l := range libs {
		if i, ok := index[l.Group]; ok {
			if l.ID.Generated() {
				views[i].Generated++
			} else {
				views[i].Manual = append(views[i].Manual, l)
			}
		} else {
			lone = append(lone, l)
		}
	}
	return views, lone
}

// byName sorts groups by name, ignoring case and accents, for the collection form's select.
func byName(groups []hub.Group) []hub.Group {
	return slices.SortedStableFunc(slices.Values(groups), func(a, b hub.Group) int {
		return cmp.Compare(hub.Fold(a.Name), hub.Fold(b.Name))
	})
}
