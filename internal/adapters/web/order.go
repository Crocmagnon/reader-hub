package web

import (
	"errors"
	"net/http"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// orderRow is an orderable item of the order page. Kind is its URL segment
// (libraries or groups); Up and Down tell whether it has a sibling that way.
type orderRow struct {
	Kind, ID, Name string
	Up, Down       bool
	Collections    []orderRow    // a group's hand-made collections
	Generated      []hub.Library // a group's generated collections
	By             hub.RepeatKey // what a repeated group generates by
}

// orderRows builds the order page's rows from the display order.
func orderRows(items []hub.OrderItem) []orderRow {
	rows := make([]orderRow, len(items))
	for i, it := range items {
		if it.Group == nil {
			rows[i] = orderRow{Kind: "libraries", ID: string(it.Library.ID), Name: it.Library.Name}
		} else {
			rows[i] = orderRow{Kind: "groups", ID: string(it.Group.ID), Name: it.Group.Name, Generated: it.Generated}
			if it.Group.Repeat != nil {
				rows[i].By = it.Group.Repeat.By
			}
			for j, l := range it.Collections {
				rows[i].Collections = append(rows[i].Collections, orderRow{Kind: "libraries", ID: string(l.ID), Name: l.Name,
					Up: j > 0, Down: j < len(it.Collections)-1})
			}
		}
		rows[i].Up, rows[i].Down = i > 0, i < len(items)-1
	}
	return rows
}

func (s *server) handleOrder(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	s.renderOrder(w, r, user, "layout")
}

// renderOrder renders part of the order page from the user's current order.
func (s *server) renderOrder(w http.ResponseWriter, r *http.Request, user reading.UserID, part string) {
	items, err := s.manage.Order(r.Context(), user)
	if err != nil {
		s.fail(w, r, "order", err)
		return
	}
	s.renderPart(w, r, http.StatusOK, "order", part, struct {
		page
		Rows []orderRow
	}{page{User: user, Title: s.locale(r).t("order.title")}, orderRows(items)})
}

// handleMove moves a collection (kind libraries) or a group (kind groups) one
// place up or down. htmx gets the new list; a browser without JavaScript is
// sent back to the page.
func (s *server) handleMove(kind string) func(http.ResponseWriter, *http.Request, reading.UserID) {
	return func(w http.ResponseWriter, r *http.Request, user reading.UserID) { s.move(w, r, user, kind) }
}

func (s *server) move(w http.ResponseWriter, r *http.Request, user reading.UserID, kind string) {
	var d hub.Direction
	switch r.PostFormValue("dir") {
	case "up":
		d = hub.Up
	case "down":
		d = hub.Down
	default:
		http.Error(w, "dir must be up or down", http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	var err error
	if kind == "groups" {
		err = s.manage.MoveGroup(r.Context(), user, hub.GroupID(id), d)
	} else {
		err = s.manage.MoveLibrary(r.Context(), user, hub.LibraryID(id), d)
	}
	htmx := r.Header.Get("HX-Request") == "true"
	switch {
	case err == nil || htmx && errors.Is(err, hub.ErrNotFound):
		// htmx swaps error responses too: an unknown item gets the up-to-date list.
		if htmx {
			s.renderOrder(w, r, user, "tree")
			return
		}
		http.Redirect(w, r, "/web/order", http.StatusSeeOther)
	case errors.Is(err, hub.ErrNotFound):
		s.notFound(w, r, user)
	default:
		s.fail(w, r, "move", err)
	}
}
