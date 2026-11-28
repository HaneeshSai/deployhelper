package api

import (
	"net/http"
	"os"
	"runtime"
	"time"

	"deployhelper/agent/internal/metrics"
	"deployhelper/agent/internal/sysunit"
)

type appMetrics struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Port   int    `json:"port"`
	Domain string `json:"domain"`
	metrics.UnitStats
}

// handleMetrics returns the latest host sample and each app's service stats.
// Add ?history=1 for the last hour of samples, which the page loads once and
// then extends by polling without it.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.Metrics.Latest()
	if !ok {
		var err error
		if cur, err = s.Metrics.Sample(time.Now()); err != nil {
			writeErr(w, http.StatusServiceUnavailable, err)
			return
		}
	}

	apps, err := s.DB.ListApps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]appMetrics, 0, len(apps))
	for _, a := range apps {
		out = append(out, appMetrics{
			ID: a.ID, Name: a.Name, Port: a.Port, Domain: a.Domain,
			UnitStats: s.Units.Read(r.Context(), sysunit.UnitName(a.Name)),
		})
	}

	host, _ := os.Hostname()
	resp := map[string]any{
		"current":  cur,
		"cpus":     runtime.NumCPU(),
		"hostname": host,
		"interval": int(metrics.SampleInterval.Seconds()),
		"apps":     out,
	}
	if r.URL.Query().Get("history") == "1" {
		resp["history"] = s.Metrics.History()
	}
	writeJSON(w, http.StatusOK, resp)
}
