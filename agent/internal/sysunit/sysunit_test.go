package sysunit

import (
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
)

func TestGeneratedUnitPassesPercentAndDollarThroughToTheShell(t *testing.T) {
	a := &db.App{Name: "shop", Workdir: "/srv/apps/shop/repo", StartCmd: `node server.js --port $PORT --stamp "$(date +%Y-%m-%d)"`}
	u := Generate(a, "/var/lib/deployhelper/env/shop.env")

	// systemd would treat %Y as a specifier and expand $PORT itself; both are doubled
	// so bash receives them literally and expands them from the unit's environment.
	if !strings.Contains(u, `$$PORT`) || !strings.Contains(u, `%%Y-%%m-%%d`) {
		t.Errorf("start command was not escaped for systemd:\n%s", u)
	}
	if strings.Contains(u, "+%Y") {
		t.Errorf("a bare %%Y would break the unit:\n%s", u)
	}
	if !strings.Contains(u, "EnvironmentFile=-/var/lib/deployhelper/env/shop.env") {
		t.Errorf("env file missing:\n%s", u)
	}
	// A line break in the command stays inside the quoted string; it can't add a directive.
	evil := &db.App{Name: "x", Workdir: "/srv/x", StartCmd: "node a.js\nExecStartPre=/bin/evil"}
	if strings.Contains(Generate(evil, ""), "\nExecStartPre=") {
		t.Errorf("a newline in the start command injected a directive:\n%s", Generate(evil, ""))
	}
}
