package web

import (
	"errors"
	"net/http"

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

// groupView is a group of the home page and its collections, generated ones included.
type groupView struct {
	Group     hub.Group
	Libraries []hub.LibraryInfo
}

// handleGroupForm shows (GET) or saves (POST) a new group, or the one of ID {id}.
func (s *server) handleGroupForm(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	id := hub.GroupID(r.PathValue("id"))
	configured := s.manage.Sources(user)
	f := groupForm{ID: id, Repeat: "none", filterForm: filtersFromLibrary(hub.Library{Sort: []hub.SortKey{{Field: hub.SortAdded}}}, configured)}
	title := "Créer un groupe"
	if id != "" {
		g, err := s.manage.Group(r.Context(), user, id)
		if errors.Is(err, hub.ErrNotFound) {
			s.notFound(w)
			return
		} else if err != nil {
			s.fail(w, r, "group", err)
			return
		}
		f.Name, title = g.Name, "Modifier « "+g.Name+" »"
		if g.Repeat != nil {
			f.Repeat, f.filterForm = string(g.Repeat.By), filtersFromLibrary(g.Repeat.Template, configured)
		}
	}
	f.page = page{User: user, Title: title}
	if r.Method != http.MethodPost {
		s.render(w, http.StatusOK, "group_form", f)
		return
	}

	tpl, ff, ok := parseFilters(r, configured)
	f.filterForm, f.Name, f.Repeat = ff, r.PostFormValue("name"), r.PostFormValue("repeat")
	g := hub.Group{ID: id, Name: f.Name}
	if f.Repeat == "none" {
		clear(f.Errors) // the template is dropped
	} else {
		if !ok {
			s.render(w, http.StatusUnprocessableEntity, "group_form", f)
			return
		}
		g.Repeat = &hub.Repeat{By: hub.RepeatKey(f.Repeat), Template: tpl}
	}
	var err error
	if id == "" {
		g.ID, err = s.manage.CreateGroup(r.Context(), user, g)
	} else {
		err = s.manage.UpdateGroup(r.Context(), user, g)
	}
	var groupErr *hub.GroupError
	switch {
	case err == nil:
		msg := "group created"
		if id != "" {
			msg = "group updated"
		}
		s.log.Info(msg, "user", user, "group", g.ID, "name", g.Name)
		http.Redirect(w, r, "/web/", http.StatusSeeOther)
		return
	case errors.Is(err, hub.ErrNotFound):
		s.notFound(w)
		return
	case errors.As(err, &groupErr) && groupErr.ID == id:
		f.FormError = fieldProblem(f.Errors, groupErr.Field, groupErr.Problem, "name", "repeat", "sources", "status", "sort", "max")
	default:
		msg, link, err := s.blocker(r, user, err)
		switch {
		case groupErr != nil && id == "" && errors.Is(err, hub.ErrNotFound): // the new group's generated ID
			f.FormError = fieldProblem(f.Errors, groupErr.Field, groupErr.Problem, "name", "repeat", "sources", "status", "sort", "max")
		case err != nil:
			s.fail(w, r, "save group", err)
			return
		default:
			f.FormError, f.OtherURL = msg, link
		}
	}
	s.render(w, http.StatusUnprocessableEntity, "group_form", f)
}

// blocker describes err, a *hub.GroupError or *hub.LibraryError about a
// stored group or collection other than the one acted on, and returns the URL
// of its form. Any other error is returned, as is hub.ErrNotFound when no
// stored group or collection has the error's ID.
func (s *server) blocker(r *http.Request, user reading.UserID, err error) (msg, link string, _ error) {
	var groupErr *hub.GroupError
	var libErr *hub.LibraryError
	switch {
	case errors.As(err, &groupErr):
		g, err := s.manage.Group(r.Context(), user, groupErr.ID)
		if err != nil {
			return "", "", err
		}
		return otherInvalid("Le groupe", g.Name, groupErr.Field, groupErr.Problem), "/web/groups/" + string(g.ID), nil
	case errors.As(err, &libErr):
		l, err := s.manage.Library(r.Context(), user, libErr.ID)
		if err != nil {
			return "", "", err
		}
		return otherInvalid("La collection", l.Name, libErr.Field, libErr.Problem), "/web/libraries/" + string(l.ID), nil
	}
	return "", "", err
}

// handleDeleteGroup shows the confirmation on GET and deletes on POST.
func (s *server) handleDeleteGroup(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	g, err := s.manage.Group(r.Context(), user, hub.GroupID(r.PathValue("id")))
	if errors.Is(err, hub.ErrNotFound) {
		s.notFound(w)
		return
	} else if err != nil {
		s.fail(w, r, "group", err)
		return
	}
	data := struct {
		page
		Name, Error, OtherURL string
	}{page: page{User: user, Title: "Supprimer un groupe"}, Name: g.Name}
	if r.Method != http.MethodPost {
		s.render(w, http.StatusOK, "group_delete", data)
		return
	}
	switch err := s.manage.DeleteGroup(r.Context(), user, g.ID); {
	case err == nil:
		s.log.Info("group deleted", "user", user, "group", g.ID, "name", g.Name)
		http.Redirect(w, r, "/web/", http.StatusSeeOther)
	case errors.Is(err, hub.ErrNotFound):
		s.notFound(w)
	default:
		// Another stored group or collection is invalid: a source left the configuration.
		if data.Error, data.OtherURL, err = s.blocker(r, user, err); err != nil {
			s.fail(w, r, "delete group", err)
			return
		}
		s.render(w, http.StatusUnprocessableEntity, "group_delete", data)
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
			views[i].Libraries = append(views[i].Libraries, l)
		} else {
			lone = append(lone, l)
		}
	}
	return views, lone
}
