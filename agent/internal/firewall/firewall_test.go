package firewall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const ssFixture = `tcp   LISTEN 0      4096         0.0.0.0:22         0.0.0.0:*    users:(("sshd",pid=812,fd=3))
tcp   LISTEN 0      4096            [::]:22            [::]:*    users:(("sshd",pid=812,fd=4))
tcp   LISTEN 0      511          0.0.0.0:80         0.0.0.0:*    users:(("caddy",pid=900,fd=8))
tcp   LISTEN 0      4096       127.0.0.1:5432       0.0.0.0:*    users:(("postgres",pid=700,fd=6))
tcp   LISTEN 0      511                *:8099             *:*    users:(("deployhelper",pid=950,fd=7))
tcp   LISTEN 0      4096   127.0.0.53%lo:53         0.0.0.0:*
udp   UNCONN 0      0            0.0.0.0:68         0.0.0.0:*
tcp   LISTEN 0      128            [::1]:3000            [::]:*    users:(("node",pid=1200,fd=19))
`

func TestParseSS(t *testing.T) {
	got := ParseSS(ssFixture)
	by := map[string]ListeningPort{}
	for _, p := range got {
		by[p.Proto+":"+itoa(p.Port)] = p
	}
	ssh := by["tcp:22"]
	if ssh.Exposure != "public" || ssh.Process != "sshd" || ssh.PID != 812 || len(ssh.Addresses) != 2 {
		t.Errorf("ssh listens on IPv4 and IPv6 and should be one public entry: %+v", ssh)
	}
	if p := by["tcp:5432"]; p.Exposure != "local" || p.Process != "postgres" {
		t.Errorf("postgres on loopback must be local only: %+v", p)
	}
	if p := by["tcp:8099"]; p.Exposure != "public" || p.Addresses[0] != "0.0.0.0" {
		t.Errorf("a * listener means every interface: %+v", p)
	}
	if p := by["tcp:53"]; p.Exposure != "local" {
		t.Errorf("a scoped loopback address (127.0.0.53%%lo) is local: %+v", p)
	}
	if p := by["tcp:3000"]; p.Exposure != "local" {
		t.Errorf("an app on ::1 is local only: %+v", p)
	}
	if p := by["udp:68"]; p.Exposure != "public" {
		t.Errorf("udp listener: %+v", p)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Port > got[i].Port {
			t.Error("ports must be sorted")
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestListeningOnThisMachine(t *testing.T) {
	ports, err := Listening(context.Background())
	if err != nil {
		t.Skipf("ss unavailable: %v", err)
	}
	for _, p := range ports {
		if p.Port <= 0 || p.Port > 65535 || (p.Exposure != "public" && p.Exposure != "local") {
			t.Errorf("implausible entry %+v", p)
		}
	}
}

const ufwActive = `Status: active

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW       Anywhere
80,443/tcp                 ALLOW       Anywhere
8080/tcp                   ALLOW       Anywhere
6000:6100/udp              ALLOW       Anywhere
5432                       ALLOW       10.0.0.0/8
Nginx Full                 ALLOW       Anywhere
22/tcp (v6)                ALLOW       Anywhere (v6)
8080/tcp (v6)              ALLOW       Anywhere (v6)
Anywhere                   DENY        203.0.113.9
`

func TestParseUFW(t *testing.T) {
	active, rules := parseUFW(ufwActive)
	if !active {
		t.Error("should be active")
	}
	find := func(port, proto string) *Rule {
		for i := range rules {
			if rules[i].Port == port && rules[i].Proto == proto {
				return &rules[i]
			}
		}
		return nil
	}
	if n := 0; true {
		for _, r := range rules {
			if r.Port == "22" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("the IPv6 twin of 22/tcp must be merged, got %d rows", n)
		}
	}
	if r := find("8080", "tcp"); r == nil || !r.Managed {
		t.Errorf("8080/tcp is a plain allow rule and removable: %+v", r)
	}
	if r := find("6000-6100", "udp"); r == nil || !r.Managed {
		t.Errorf("a range is removable: %+v", r)
	}
	if r := find("5432", ""); r == nil || r.Managed || r.From != "10.0.0.0/8" {
		t.Errorf("a source-restricted rule is shown but not managed here: %+v", r)
	}
	if r := find("80,443", "tcp"); r == nil || r.Managed {
		t.Errorf("a port list isn't managed here: %+v", r)
	}
	var svc, deny bool
	for _, r := range rules {
		svc = svc || r.Service == "Nginx Full"
		deny = deny || (r.Action == "deny" && r.From == "203.0.113.9")
	}
	if !svc || !deny {
		t.Errorf("service and deny rules should be listed: %+v", rules)
	}
	if active, _ := parseUFW("Status: inactive\n"); active {
		t.Error("inactive misread as active")
	}
}

type recorder struct {
	calls   [][]string
	replies map[string]string
	fail    map[string]error
}

func (r *recorder) exec(_ context.Context, name string, args ...string) (string, error) {
	call := append([]string{name}, args...)
	r.calls = append(r.calls, call)
	key := strings.Join(call, " ")
	if err := r.fail[key]; err != nil {
		return "", err
	}
	return r.replies[key], nil
}

func newUFW(r *recorder) Backend {
	b, _ := New("ufw", r.exec, []int{22, 8099})
	return b
}

func TestUFWCommands(t *testing.T) {
	r := &recorder{}
	b := newUFW(r)
	ctx := context.Background()

	if err := b.Allow(ctx, "8080", "tcp"); err != nil {
		t.Fatal(err)
	}
	if err := b.Allow(ctx, "6000-6100", "udp"); err != nil {
		t.Fatal(err)
	}
	if err := b.Remove(ctx, "8080", "tcp"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"ufw", "allow", "8080/tcp"},
		{"ufw", "allow", "6000:6100/udp"},
		{"ufw", "--force", "delete", "allow", "8080/tcp"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("commands:\n got %v\nwant %v", r.calls, want)
	}
}

func TestUFWNeverRunsHostileInputAndProtectsAccess(t *testing.T) {
	r := &recorder{}
	b := newUFW(r)
	ctx := context.Background()

	for _, bad := range []struct{ port, proto string }{
		{"8080; rm -rf /", "tcp"}, {"$(id)", "tcp"}, {"0", "tcp"}, {"70000", "tcp"}, {"9000-8000", "tcp"},
		{"8080", "tcp; id"}, {"8080", "icmp"}, {"", "tcp"}, {"-1", "tcp"}, {"8080 8081", "tcp"},
	} {
		var ie *InputError
		if err := b.Allow(ctx, bad.port, bad.proto); !errors.As(err, &ie) {
			t.Errorf("Allow(%q,%q) should be refused, got %v", bad.port, bad.proto, err)
		}
	}
	if len(r.calls) != 0 {
		t.Errorf("rejected input still ran commands: %v", r.calls)
	}

	// SSH, the panel's own port, and any range covering them must stay open.
	for _, port := range []string{"22", "8099", "8000-9000", "1-100"} {
		var ie *InputError
		if err := b.Remove(ctx, port, "tcp"); !errors.As(err, &ie) {
			t.Errorf("closing %s must be refused, got %v", port, err)
		}
	}
	if len(r.calls) != 0 {
		t.Errorf("refused removals still ran commands: %v", r.calls)
	}
}

func TestUFWEnableOpensProtectedPortsFirst(t *testing.T) {
	r := &recorder{}
	msg, err := newUFW(r).Enable(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"ufw", "allow", "22/tcp"},
		{"ufw", "allow", "8099/tcp"},
		{"ufw", "--force", "enable"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("enable must allow SSH and the panel before turning on:\n got %v\nwant %v", r.calls, want)
	}
	if !strings.Contains(msg, "22") {
		t.Errorf("message: %s", msg)
	}

	// If opening SSH fails, the firewall must not be turned on.
	r2 := &recorder{fail: map[string]error{"ufw allow 22/tcp": errors.New("boom")}}
	if _, err := newUFW(r2).Enable(context.Background()); err == nil {
		t.Error("enable must fail when SSH couldn't be allowed")
	}
	for _, c := range r2.calls {
		if c[len(c)-1] == "enable" {
			t.Error("ufw was enabled even though allowing SSH failed")
		}
	}
}

func TestUFWStatusMarksProtected(t *testing.T) {
	r := &recorder{replies: map[string]string{"ufw status": ufwActive}}
	st, err := newUFW(r).Status(context.Background())
	if err != nil || !st.Active {
		t.Fatalf("%v %+v", err, st)
	}
	for _, rule := range st.Rules {
		if rule.Port == "22" && (!rule.Protected || rule.Managed) {
			t.Errorf("SSH must be protected and not removable: %+v", rule)
		}
		if rule.Port == "8080" && (rule.Protected || !rule.Managed) {
			t.Errorf("8080 should be removable: %+v", rule)
		}
	}
}

func TestFirewalld(t *testing.T) {
	r := &recorder{replies: map[string]string{
		"firewall-cmd --state":                     "running",
		"firewall-cmd --permanent --list-ports":    "8080/tcp 5000-5010/udp 8099/tcp",
		"firewall-cmd --permanent --list-services": "ssh dhcpv6-client",
	}}
	b, _ := New("firewalld", r.exec, []int{22, 8099})
	ctx := context.Background()

	st, err := b.Status(ctx)
	if err != nil || !st.Active {
		t.Fatalf("%v %+v", err, st)
	}
	var ssh, p8080, p8099 *Rule
	for i := range st.Rules {
		switch {
		case st.Rules[i].Service == "ssh":
			ssh = &st.Rules[i]
		case st.Rules[i].Port == "8080":
			p8080 = &st.Rules[i]
		case st.Rules[i].Port == "8099":
			p8099 = &st.Rules[i]
		}
	}
	if ssh == nil || !ssh.Protected || p8080 == nil || !p8080.Managed || p8099 == nil || !p8099.Protected {
		t.Errorf("rules: %+v", st.Rules)
	}

	r.calls = nil
	if err := b.Allow(ctx, "6000:6100", "tcp"); err != nil {
		t.Fatal(err)
	}
	if err := b.Remove(ctx, "8080", "tcp"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"firewall-cmd", "--permanent", "--add-port=6000-6100/tcp"},
		{"firewall-cmd", "--reload"},
		{"firewall-cmd", "--permanent", "--remove-port=8080/tcp"},
		{"firewall-cmd", "--reload"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("commands:\n got %v\nwant %v", r.calls, want)
	}
	var ie *InputError
	if err := b.Remove(ctx, "8099", "tcp"); !errors.As(err, &ie) {
		t.Errorf("the panel's port must not be removable: %v", err)
	}

	inactive := &recorder{fail: map[string]error{"firewall-cmd --state": errors.New("not running")}}
	b2, _ := New("firewalld", inactive.exec, nil)
	if st, err := b2.Status(ctx); err != nil || st.Active {
		t.Errorf("not running: %v %+v", err, st)
	}
}

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if got := Detect("ufw"); got != "" {
		t.Errorf("nothing installed: got %q", got)
	}
	for _, bin := range []string{"ufw", "firewall-cmd"} {
		os.WriteFile(filepath.Join(dir, bin), []byte("#!/bin/sh\n"), 0o755)
	}
	if got := Detect("firewalld"); got != "firewalld" {
		t.Errorf("the distro's preference wins when installed: got %q", got)
	}
	os.Remove(filepath.Join(dir, "firewall-cmd"))
	if got := Detect("firewalld"); got != "ufw" {
		t.Errorf("falls back to what is installed: got %q", got)
	}
}
