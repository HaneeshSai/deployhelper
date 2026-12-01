package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"deployhelper/agent/internal/privileged"
	"deployhelper/agent/internal/services"
	"deployhelper/agent/internal/sysunit"
)

// The Services page lists every systemd service on the server, whoever made it,
// and starts, stops, restarts, enables and disables them. Services deployhelper
// wrote for its own apps are marked so you can jump to the app.

type serviceRow struct {
	services.Service
	// App is the deployhelper app this service runs, if it is one of ours.
	App   string `json:"app,omitempty"`
	AppID string `json:"appId,omitempty"`
	Self  bool   `json:"self,omitempty"` // the console's own agent
}

func (s *Server) decorateService(sv services.Service, appByUnit map[string][2]string) serviceRow {
	row := serviceRow{Service: sv}
	if a, ok := appByUnit[sv.Unit]; ok {
		row.App, row.AppID = a[0], a[1]
	}
	row.Self = sv.Unit == "deployhelper-agent.service"
	return row
}

func (s *Server) appUnits() map[string][2]string {
	out := map[string][2]string{}
	apps, _ := s.DB.ListApps()
	for _, a := range apps {
		out[sysunit.UnitName(a.Name)] = [2]string{a.Name, a.ID}
	}
	return out
}

func (s *Server) handleServicesList(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	list, err := services.List(ctx)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	byUnit := s.appUnits()
	rows := make([]serviceRow, 0, len(list))
	for _, sv := range list {
		rows = append(rows, s.decorateService(sv, byUnit))
	}
	writeJSON(w, http.StatusOK, rows)
}

type serviceDetail struct {
	services.Detail
	App   string `json:"app,omitempty"`
	AppID string `json:"appId,omitempty"`
	Self  bool   `json:"self,omitempty"`
}

func (s *Server) handleServiceGet(w http.ResponseWriter, r *http.Request) {
	unit := r.PathValue("unit")
	if !services.ValidUnit(unit) {
		writeErr(w, http.StatusBadRequest, errors.New("not a service name"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	d, err := services.Get(ctx, unit)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	out := serviceDetail{Detail: *d, Self: unit == "deployhelper-agent.service"}
	if a, ok := s.appUnits()[unit]; ok {
		out.App, out.AppID = a[0], a[1]
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUnitAction(w http.ResponseWriter, r *http.Request) {
	unit, action := r.PathValue("unit"), r.PathValue("action")
	if !services.ValidUnit(unit) {
		writeErr(w, http.StatusBadRequest, errors.New("not a service name"))
		return
	}
	pw, ok := s.sudoFor(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := services.Control(ctx, action, unit, privileged.Options{Password: pw}); err != nil {
		switch {
		case errors.Is(err, privileged.ErrBadPassword):
			writeErr(w, http.StatusForbidden, err)
		case errors.Is(err, privileged.ErrNeedsRoot):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "needs_root"})
		case strings.Contains(err.Error(), "can't be") || strings.Contains(err.Error(), "unknown action"):
			writeErr(w, http.StatusForbidden, err)
		default:
			writeErr(w, http.StatusBadRequest, err)
		}
		return
	}
	s.audit(r, action+" service "+unit)
	if d, err := services.Get(ctx, unit); err == nil {
		writeJSON(w, http.StatusOK, serviceDetail{Detail: *d, Self: unit == "deployhelper-agent.service"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "done"})
}
