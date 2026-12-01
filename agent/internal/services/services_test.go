package services

import (
	"context"
	"strings"
	"testing"

	"deployhelper/agent/internal/privileged"
)

const listUnits = `  accounts-daemon.service        loaded    active   running Accounts Service
● badapp.service                 loaded    failed   failed  My bad app
  caddy.service                  loaded    active   running Caddy
  deployhelper-shop.service      loaded    active   running deployhelper managed app: shop
  ghost.service                  not-found inactive dead    ghost.service
  nginx.service                  loaded    inactive dead    A high performance web server
`

func TestParseListUnits(t *testing.T) {
	got := ParseListUnits(listUnits)
	if len(got) != 6 {
		t.Fatalf("got %d units, want 6: %+v", len(got), got)
	}
	bad := got[1]
	if bad.Unit != "badapp.service" || bad.Active != "failed" || bad.Description != "My bad app" {
		t.Errorf("failed unit (with the ● marker) = %+v", bad)
	}
	if got[4].Load != "not-found" {
		t.Errorf("ghost = %+v", got[4])
	}
	if got[0].Name != "accounts-daemon" || got[0].Description != "Accounts Service" {
		t.Errorf("first = %+v", got[0])
	}
}

func TestParseUnitFilesAndShow(t *testing.T) {
	m := ParseUnitFiles("caddy.service enabled enabled\nnginx.service disabled enabled\nfoo.socket enabled enabled\n")
	if m["caddy.service"] != "enabled" || m["nginx.service"] != "disabled" || len(m) != 2 {
		t.Errorf("unit files = %v", m)
	}
	blocks := ParseShow("Id=a.service\nFragmentPath=/etc/systemd/system/a.service\n\nId=b.service\nFragmentPath=\n")
	if len(blocks) != 2 || blocks[0]["FragmentPath"] != "/etc/systemd/system/a.service" || blocks[1]["Id"] != "b.service" {
		t.Errorf("show blocks = %v", blocks)
	}
}

func TestExecLine(t *testing.T) {
	v := "{ path=/usr/bin/node ; argv[]=/usr/bin/node server.js --port 3000 ; ignore_errors=no ; start_time=[n/a] }"
	if got := execLine(v); got != "/usr/bin/node server.js --port 3000" {
		t.Errorf("execLine = %q", got)
	}
}

func TestValidUnitRefusesAnythingThatIsNotAServiceName(t *testing.T) {
	for _, ok := range []string{"nginx.service", "my-app.service", "getty@tty1.service", "user@1000.service", "a_b.service", `systemd-fsck@dev-disk-by\x2duuid.service`} {
		if !ValidUnit(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "nginx", "--now.service", "a b.service", "a;rm.service", "../x.service", "a.service\nb", "$(id).service", "x.socket"} {
		if ValidUnit(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestProtectedServicesCannotBeStopped(t *testing.T) {
	for _, u := range []string{"deployhelper-agent.service", "sshd.service", "ssh.service", "dbus.service"} {
		for _, a := range []string{"stop", "disable", "restart"} {
			err := Control(context.Background(), a, u, privileged.Options{})
			if err == nil || !strings.Contains(err.Error(), "can't be") {
				t.Errorf("%s %s: %v", a, u, err)
			}
		}
	}
	if err := Control(context.Background(), "explode", "nginx.service", privileged.Options{}); err == nil || !strings.Contains(err.Error(), "unknown action") {
		t.Errorf("unknown action: %v", err)
	}
	if err := Control(context.Background(), "stop", "--help", privileged.Options{}); err == nil {
		t.Error("an option-like unit name was accepted")
	}
}
