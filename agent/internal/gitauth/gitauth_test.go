package gitauth

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"deployhelper/agent/internal/gittest"
	"deployhelper/agent/internal/layout"
)

func paths(t *testing.T) layout.Paths {
	t.Helper()
	root := t.TempDir()
	p, err := layout.New(filepath.Join(root, "data"), filepath.Join(root, "apps"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGenerateKey(t *testing.T) {
	p := paths(t)
	k, err := GenerateKey(p, "app1", "deployhelper:shop")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(k.PublicKey, "ssh-ed25519 ") || !strings.HasPrefix(k.Fingerprint, "SHA256:") {
		t.Fatalf("unexpected key %+v", k)
	}
	if fi, _ := os.Stat(p.KeyPath("app1")); fi.Mode().Perm() != 0o600 {
		t.Errorf("private key mode %v, want 0600", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(p.KeyDir("app1")); fi.Mode().Perm() != 0o700 {
		t.Errorf("key dir mode %v, want 0700", fi.Mode().Perm())
	}

	raw, _ := os.ReadFile(p.KeyPath("app1"))
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		t.Fatalf("private key isn't valid OpenSSH: %v", err)
	}
	if got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); !strings.HasPrefix(k.PublicKey, got) {
		t.Error("public key doesn't match the private key")
	}
	// The real ssh-keygen must agree that the file is a usable key.
	if _, err := exec.LookPath("ssh-keygen"); err == nil {
		out, err := exec.Command("ssh-keygen", "-y", "-f", p.KeyPath("app1")).Output()
		if err != nil || !strings.HasPrefix(k.PublicKey, strings.TrimSpace(string(out))) {
			t.Errorf("ssh-keygen disagrees: %v %q", err, out)
		}
	}

	loaded, err := LoadKey(p, "app1")
	if err != nil || loaded.Fingerprint != k.Fingerprint {
		t.Errorf("LoadKey: %v %+v", err, loaded)
	}
	k2, _ := GenerateKey(p, "app1", "deployhelper:shop")
	if k2.PublicKey == k.PublicKey {
		t.Error("regenerating must produce a new key")
	}
	if err := RemoveKey(p, "app1"); err != nil {
		t.Fatal(err)
	}
	if k, err := LoadKey(p, "app1"); k != nil || err != nil {
		t.Errorf("after remove: %+v %v", k, err)
	}
}

func TestNormalizeRepoURL(t *testing.T) {
	cases := []struct {
		method Method
		in     string
		want   string
	}{
		{SSH, "https://github.com/acme/shop", "git@github.com:acme/shop.git"},
		{SSH, "https://github.com/acme/shop.git", "git@github.com:acme/shop.git"},
		{SSH, "git@github.com:acme/shop.git", "git@github.com:acme/shop.git"},
		{SSH, "ssh://git@git.example.com:2222/acme/shop.git", "ssh://git@git.example.com:2222/acme/shop.git"},
		{Token, "git@github.com:acme/shop.git", "https://github.com/acme/shop.git"},
		{Token, "https://github.com/acme/shop", "https://github.com/acme/shop.git"},
		{Token, "https://user:pw@gitlab.com/acme/shop.git", "https://gitlab.com/acme/shop.git"},
		{None, "https://github.com/acme/shop", "https://github.com/acme/shop"},
	}
	for _, c := range cases {
		got, err := NormalizeRepoURL(c.method, c.in)
		if err != nil || got != c.want {
			t.Errorf("%s %q -> %q, %v; want %q", c.method, c.in, got, err, c.want)
		}
	}
}

func TestNormalizeRepoURLRejectsDangerousInput(t *testing.T) {
	for _, bad := range []string{
		"", "   ",
		"--upload-pack=touch /tmp/pwned",
		"-oProxyCommand=id",
		"ext::sh -c id",
		"file:///etc/passwd",
		"/srv/private/repo",
		"https://github.com/a/b; rm -rf /",
		"https://github.com/a/b`id`",
		"https://github.com/a/b\nmore",
		"https://github.com/",
		"ftp://example.com/a/b",
	} {
		for _, m := range []Method{None, SSH, Token} {
			if got, err := NormalizeRepoURL(m, bad); err == nil {
				t.Errorf("%s %q was accepted as %q", m, bad, got)
			}
		}
	}
	if _, err := NormalizeRepoURL(Token, "http://example.com/a/b"); err == nil {
		t.Error("tokens over plain http must be refused")
	}
}

func TestEnvNeverPutsTheTokenOnACommandLine(t *testing.T) {
	p := layout.Paths{Data: "/var/lib/deployhelper", Apps: "/srv/x"}
	env := strings.Join(Env(p, "abc", Token, "", "s3cret"), "\n")
	if !strings.Contains(env, "DEPLOYHELPER_GIT_TOKEN=s3cret") || !strings.Contains(env, "GIT_ASKPASS=/var/lib/deployhelper/bin/git-askpass") {
		t.Errorf("token env wrong:\n%s", env)
	}
	if strings.Contains(strings.Join(Env(p, "abc", SSH, "", ""), " "), "s3cret") {
		t.Error("ssh env must not carry a token")
	}
	sshEnv := strings.Join(Env(p, "abc", SSH, "", ""), "\n")
	if !strings.Contains(sshEnv, "GIT_ASKPASS=/var/lib/deployhelper/bin/git-askpass") {
		t.Error("every method must pin GIT_ASKPASS so git never falls back to a GUI/terminal prompt")
	}
	for _, want := range []string{"-F /dev/null", "IdentityAgent=none", "IdentitiesOnly=yes", "BatchMode=yes", "accept-new", "'/var/lib/deployhelper/keys/abc/id_ed25519'"} {
		if !strings.Contains(sshEnv, want) {
			t.Errorf("ssh env missing %q:\n%s", want, sshEnv)
		}
	}
}

func TestTokenAccessAgainstARealGitServer(t *testing.T) {
	root := t.TempDir()
	gittest.BareRepo(t, root)
	srv := gittest.TokenServer(t, root, "ci-bot", "good-token")

	p := paths(t)
	url := srv.URL + "/repo.git"
	ctx := context.Background()

	if r := TestAccess(ctx, p, "a1", Token, url, "main", "ci-bot", "good-token"); !r.OK {
		t.Fatalf("right token rejected: %s", r.Message)
	}
	if r := TestAccess(ctx, p, "a1", Token, url, "main", "ci-bot", "bad-token"); r.OK || !strings.Contains(r.Message, "token was rejected") {
		t.Errorf("wrong token: %+v", r)
	}
	if r := TestAccess(ctx, p, "a1", Token, url, "nope", "ci-bot", "good-token"); r.OK || !strings.Contains(r.Message, `"nope"`) {
		t.Errorf("missing branch: %+v", r)
	}
	if r := TestAccess(ctx, p, "a1", None, url, "main", "", ""); r.OK {
		t.Error("a private repo must not be reachable without a token")
	}

	// The deploy script's own git commands must work with the same environment,
	// and the token must not end up in the checkout's git config.
	dest := filepath.Join(t.TempDir(), "repo")
	cmd := exec.Command("git", "-c", "credential.helper=", "clone", "--branch", "main", "--", url, dest)
	cmd.Env = append(os.Environ(), Env(p, "a1", Token, "ci-bot", "good-token")...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	cfg, _ := os.ReadFile(filepath.Join(dest, ".git", "config"))
	if strings.Contains(string(cfg), "good-token") {
		t.Error("the token leaked into .git/config")
	}
}

func TestSSHDeployKeyAgainstARealSSHD(t *testing.T) {
	dir := t.TempDir()
	bare := gittest.BareRepo(t, dir)
	p := paths(t)
	key, err := GenerateKey(p, "a1", "deployhelper:test")
	if err != nil {
		t.Fatal(err)
	}
	rawURL, sshdLog := gittest.SSHD(t, dir, bare, key.PublicKey)

	url, err := NormalizeRepoURL(SSH, rawURL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if r := TestAccess(ctx, p, "a1", SSH, url, "main", "", ""); !r.OK {
		t.Fatalf("deploy key rejected: %s\n%s", r.Message, sshdLog())
	}
	if fi, err := os.Stat(p.KnownHosts()); err != nil || fi.Size() == 0 {
		t.Error("the server's host key should have been pinned in the agent's known_hosts")
	}

	// A different key must be turned away, with advice about deploy keys.
	if _, err := GenerateKey(p, "other", "x"); err != nil {
		t.Fatal(err)
	}
	if r := TestAccess(ctx, p, "other", SSH, url, "main", "", ""); r.OK || !strings.Contains(r.Message, "rejected this deploy key") {
		t.Errorf("unauthorised key: %+v", r)
	}

	dest := filepath.Join(t.TempDir(), "repo")
	cmd := exec.Command("git", "-c", "credential.helper=", "clone", "--branch", "main", "--", url, dest)
	cmd.Env = append(os.Environ(), Env(p, "a1", SSH, "", "")...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone over ssh: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "README")); string(b) != "hello" {
		t.Errorf("cloned content %q", b)
	}
}

func TestTheServersOwnAccessKeepsRootsCredentialsAndHelpers(t *testing.T) {
	if !System.Valid() || Method("anything-else").Valid() {
		t.Fatal("system must be a valid method and unknown ones must not be")
	}
	env := Env(paths(t), "app-1", System, "", "")
	// Root's own keys, ~/.ssh/config and agent stay in use: no askpass, no -F /dev/null, no
	// key of deployhelper's. Only prompts are off and a first-seen host key is accepted.
	joined := strings.Join(env, "\n")
	if len(env) != 2 || env[0] != "GIT_TERMINAL_PROMPT=0" || !strings.Contains(joined, "StrictHostKeyChecking=accept-new") ||
		strings.Contains(joined, "ASKPASS") || strings.Contains(joined, "/dev/null") || strings.Contains(joined, "IdentitiesOnly") || strings.Contains(joined, " -i ") {
		t.Errorf("the server's own access must not be isolated or given deployhelper's credentials: %v", env)
	}
	// no credential helper is switched off, and a URL is not rewritten
	if GitPrefix(System) != "git" || GitPrefix(SSH) != "git "+NoCredentialHelper || GitPrefix(None) != "git "+NoCredentialHelper {
		t.Errorf("prefixes: %q %q %q", GitPrefix(System), GitPrefix(SSH), GitPrefix(None))
	}
	for _, raw := range []string{"git@github.com:acme/app.git", "https://github.com/acme/app.git"} {
		if got, err := NormalizeRepoURL(System, raw); err != nil || got != raw {
			t.Errorf("NormalizeRepoURL(system, %q) = %q, %v", raw, got, err)
		}
	}
}

func TestAlternateRepoURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/you/repo":       "git@github.com:you/repo.git",
		"https://github.com/you/repo.git":   "git@github.com:you/repo.git",
		"git@github.com:you/repo.git":       "https://github.com/you/repo.git",
		"ssh://git@github.com/you/repo.git": "https://github.com/you/repo.git",
		"-bad":                              "",
	}
	for in, want := range cases {
		if got := AlternateRepoURL(in); got != want {
			t.Errorf("AlternateRepoURL(%q) = %q, want %q", in, got, want)
		}
	}
}
