package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

type deviceForm struct {
	page
	Name, Client string
	Errors       map[string]string
}

func (s *server) handleNewDevice(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	s.render(w, r, http.StatusOK, "devices_new", deviceForm{page: page{User: user, Title: s.locale(r).t("devices.add"), Config: true}})
}

func (s *server) handleAddDevice(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	l := s.locale(r)
	f := deviceForm{page: page{User: user, Title: l.t("devices.add"), Config: true},
		Name: strings.TrimSpace(r.PostFormValue("name")), Client: r.PostFormValue("client"), Errors: map[string]string{}}
	client, err := hub.ParseClientType(f.Client)
	if err != nil {
		f.Errors["client"] = l.t("devices.choose_client")
	} else {
		token, id, err := s.manage.AddDevice(r.Context(), user, f.Name, client)
		switch {
		case errors.Is(err, hub.ErrEmptyName):
			f.Errors["name"] = l.t("problem.name.required")
		case err != nil:
			s.fail(w, r, "add device", err)
			return
		default:
			s.log.Info("device added", "user", user, "device", id, "name", f.Name)
			s.render(w, r, http.StatusOK, "device_token", struct {
				page
				Name, Token, DeviceURL string
			}{page{User: user, Title: l.t("devices.added_title"), Config: true}, f.Name, token, s.cfg.DeviceURL})
			return
		}
	}
	s.render(w, r, http.StatusUnprocessableEntity, "devices_new", f)
}

// handleRevokeDevice shows the confirmation on GET and revokes on POST.
func (s *server) handleRevokeDevice(w http.ResponseWriter, r *http.Request, user reading.UserID) {
	devs, err := s.manage.Devices(r.Context(), user)
	if err != nil {
		s.fail(w, r, "devices", err)
		return
	}
	i := slices.IndexFunc(devs, func(d hub.DeviceInfo) bool { return string(d.ID) == r.PathValue("id") })
	if i < 0 {
		s.notFound(w, r, user)
		return
	}
	dev := devs[i]
	if r.Method != http.MethodPost {
		s.render(w, r, http.StatusOK, "device_revoke", struct {
			page
			Name string
		}{page{User: user, Title: s.locale(r).t("devices.revoke_title"), Config: true}, dev.Name})
		return
	}
	switch err := s.manage.RevokeDevice(r.Context(), user, dev.ID); {
	case errors.Is(err, hub.ErrNotFound):
		s.notFound(w, r, user)
	case err != nil:
		s.fail(w, r, "revoke device", err)
	default:
		s.log.Info("device revoked", "user", user, "device", dev.ID, "name", dev.Name)
		http.Redirect(w, r, "/web/config", http.StatusSeeOther)
	}
}
