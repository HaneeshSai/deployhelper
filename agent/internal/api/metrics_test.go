package api

import (
	"encoding/json"
	"os"
	"testing"

	"deployhelper/agent/internal/metrics"
)

func TestMetricsEndpoint(t *testing.T) {
	if _, err := os.Stat("/proc/stat"); err != nil {
		t.Skip("no /proc")
	}
	s := newDeployServer(t)
	s.Metrics = metrics.NewCollector()
	s.Units = metrics.NewUnitReader()
	newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")

	code, raw := do(t, s.handleMetrics, "GET", "", nil)
	var got struct {
		Current struct {
			MemTotal uint64 `json:"memTotal"`
		} `json:"current"`
		CPUs    int              `json:"cpus"`
		Apps    []map[string]any `json:"apps"`
		History []any            `json:"history"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil || code != 200 {
		t.Fatalf("%d %s %v", code, raw, err)
	}
	if got.Current.MemTotal == 0 || got.CPUs == 0 {
		t.Errorf("host numbers missing: %s", raw)
	}
	if len(got.Apps) != 1 || got.Apps[0]["name"] != "shop" || got.Apps[0]["state"] == nil {
		t.Errorf("app metrics missing: %s", raw)
	}
	if got.History != nil {
		t.Error("history must only be sent when asked for")
	}
}
