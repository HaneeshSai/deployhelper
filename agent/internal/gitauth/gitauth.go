// Package gitauth handles how the agent authenticates to git remotes: per-app
// SSH deploy keys, HTTPS access tokens, or nothing for public repositories.
package gitauth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/runner"
)

type Method string

const (
	None  Method = "none"  // public repository
	SSH   Method = "ssh"   // per-app deploy key
	Token Method = "token" // HTTPS access token
	// System uses the git access already on the server: the SSH keys and stored credentials of
	// whoever runs git (for an adopted project, the user who owns its folder). It is what a
	// pull by hand relies on, so an existing project keeps working without new keys on GitHub.
	// Nothing is isolated.
	System Method = "system"
)

func (m Method) Valid() bool { return m == None || m == SSH || m == Token || m == System }

// ---- deploy keys ----

type DeployKey struct {
	PublicKey   string `json:"publicKey"`
	Fingerprint string `json:"fingerprint"`
}

func describe(pubLine string) (*DeployKey, error) {
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pubLine))
	if err != nil {
		return nil, err
	}
	return &DeployKey{PublicKey: strings.TrimSpace(pubLine), Fingerprint: ssh.FingerprintSHA256(pk)}, nil
}

// GenerateKey creates a fresh ed25519 key pair for an app, replacing any
// existing one. The private key never leaves the agent's keys folder.
func GenerateKey(p layout.Paths, appID, comment string) (*DeployKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return nil, err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	pubLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))) + " " + comment

	dir := p.KeyDir(appID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	keyPath := p.KeyPath(appID)
	// Remove first so a leftover file with looser permissions can't be reused.
	_ = os.Remove(keyPath)
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyPath+".pub", []byte(pubLine+"\n"), 0o644); err != nil {
		return nil, err
	}
	return describe(pubLine)
}

// LoadKey returns the public half of an app's deploy key, or (nil, nil) if it
// has none.
func LoadKey(p layout.Paths, appID string) (*DeployKey, error) {
	b, err := os.ReadFile(p.KeyPath(appID) + ".pub")
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return describe(string(b))
}

func RemoveKey(p layout.Paths, appID string) error {
	return os.RemoveAll(p.KeyDir(appID))
}

// ---- repository URLs ----

var scpRe = regexp.MustCompile(`^([A-Za-z0-9._-]+)@([A-Za-z0-9.-]+):(.+)$`)

type repoRef struct {
	scheme, user, host, port, path string
}

// parseRepo accepts only forms that are safe to hand to `git clone`. It
// rejects anything starting with "-" (option injection), and transports such as
// ext:: and file:// (command execution and local file access).
func parseRepo(raw string) (repoRef, error) {
	raw = strings.TrimSpace(raw)
	switch {
	case raw == "":
		return repoRef{}, errors.New("enter the repository URL")
	case strings.HasPrefix(raw, "-"):
		return repoRef{}, errors.New("that isn't a repository URL")
	case strings.ContainsAny(raw, " \t\r\n\x00'\"`\\$;|&<>"):
		return repoRef{}, errors.New("the repository URL contains characters that aren't allowed")
	}

	if m := scpRe.FindStringSubmatch(raw); m != nil && !strings.Contains(raw, "://") {
		return repoRef{scheme: "ssh", user: m[1], host: m[2], path: strings.TrimPrefix(m[3], "/")}, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return repoRef{}, errors.New("use an https:// or git@host:owner/repo URL")
	}
	switch u.Scheme {
	case "https", "http", "ssh", "git":
	default:
		return repoRef{}, fmt.Errorf("the %q transport isn't supported; use https:// or git@host:owner/repo", u.Scheme)
	}
	ref := repoRef{scheme: u.Scheme, host: u.Hostname(), port: u.Port(), path: strings.TrimPrefix(u.Path, "/")}
	if ref.path == "" {
		return repoRef{}, errors.New("the repository URL has no owner/repo path")
	}
	if u.User != nil && u.Scheme == "ssh" {
		ref.user = u.User.Username()
	}
	return ref, nil
}

// NormalizeRepoURL validates raw and rewrites it into the form the access
// method needs: SSH keys need an SSH URL, tokens need HTTPS.
func NormalizeRepoURL(method Method, raw string) (string, error) {
	ref, err := parseRepo(raw)
	if err != nil {
		return "", err
	}
	switch method {
	case SSH:
		if ref.scheme == "ssh" && ref.port == "" {
			return fmt.Sprintf("%s@%s:%s", firstNonEmpty(ref.user, "git"), ref.host, ref.path), nil
		}
		if ref.scheme == "ssh" {
			return fmt.Sprintf("ssh://%s@%s:%s/%s", firstNonEmpty(ref.user, "git"), ref.host, ref.port, ref.path), nil
		}
		// https://host/owner/repo -> git@host:owner/repo.git
		return fmt.Sprintf("git@%s:%s", ref.host, withGitSuffix(ref.path)), nil
	case Token:
		if ref.scheme == "http" {
			return "", errors.New("access tokens must not be sent over plain http; use an https:// URL")
		}
		if ref.scheme == "git" {
			return "", errors.New("the git:// protocol can't carry a token; use an https:// URL")
		}
		host := ref.host
		if ref.scheme == "https" && ref.port != "" {
			host += ":" + ref.port
		}
		return fmt.Sprintf("https://%s/%s", host, withGitSuffix(ref.path)), nil
	default:
		return strings.TrimSpace(raw), nil
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func withGitSuffix(p string) string {
	p = strings.TrimSuffix(p, "/")
	if strings.HasSuffix(p, ".git") {
		return p
	}
	return p + ".git"
}

// ---- running git with credentials ----

// NoCredentialHelper is passed to every git command the agent runs. Without it
// a system-wide credential helper could save an access token to disk in plain
// text, or silently reuse a different saved login instead of the app's own.
const NoCredentialHelper = "-c credential.helper="

// GitPrefix is `git` plus the flags every deploy command carries: with an isolated access
// method the credential helpers are off, so a token never reaches a helper or
// ~/.git-credentials; with the server's own access they are left as they are.
func GitPrefix(m Method) string {
	if m == System {
		return "git"
	}
	return "git " + NoCredentialHelper
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

const askPassScript = `#!/bin/sh
# Without a token there is nothing to give: fail fast instead of letting git
# fall back to a graphical or terminal prompt that would hang a deploy.
[ -n "$DEPLOYHELPER_GIT_TOKEN" ] || exit 1
case "$1" in
  Username*) printf '%s\n' "$DEPLOYHELPER_GIT_USER" ;;
  *) printf '%s\n' "$DEPLOYHELPER_GIT_TOKEN" ;;
esac
`

// EnsureAskPass writes the helper git calls to fetch a username or token. The
// token itself only ever travels in the process environment, never on a command
// line and never in the repository's .git/config.
func EnsureAskPass(p layout.Paths) error {
	if err := os.MkdirAll(p.Bin(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p.AskPass(), []byte(askPassScript), 0o700)
}

// Env returns the environment variables git needs to authenticate for an app.
func Env(p layout.Paths, appID string, method Method, tokenUser, token string) []string {
	return EnvWith(p.AskPass(), p.KnownHosts(), p.KeyPath(appID), method, tokenUser, token)
}

// EnvWith is Env with the helper files in places of the caller's choosing.
func EnvWith(askPass, knownHosts, keyPath string, method Method, tokenUser, token string) []string {
	if method == System {
		// The server's own access: the ~/.ssh keys and credential helper of whoever runs git.
		// Only prompts that would hang a background deploy are switched off, and a host this
		// user has never connected to (github.com on a fresh root account) is accepted on first
		// use instead of failing host key verification.
		return []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new"}
	}
	env := []string{"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=" + askPass}
	// -F /dev/null ignores ~/.ssh/config and /etc/ssh/ssh_config so a deploy behaves the
	// same on every server (no reused ControlMaster connections, agents or proxies).
	sshBase := "ssh -F /dev/null -o IdentityAgent=none -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=" + shQuote(knownHosts)
	switch method {
	case SSH:
		env = append(env, "GIT_SSH_COMMAND="+sshBase+" -o IdentitiesOnly=yes -i "+shQuote(keyPath))
	case Token:
		env = append(env,
			"GIT_SSH_COMMAND="+sshBase,
			"DEPLOYHELPER_GIT_USER="+firstNonEmpty(tokenUser, "x-access-token"),
			"DEPLOYHELPER_GIT_TOKEN="+token,
		)
	default:
		env = append(env, "GIT_SSH_COMMAND="+sshBase)
	}
	return env
}

// ---- testing access ----

type AccessResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// TestAccess checks that the repository is reachable with the given
// credentials and that the branch exists, without cloning anything.
func TestAccess(ctx context.Context, p layout.Paths, appID string, method Method, repoURL, branch, tokenUser, token string) AccessResult {
	if method == SSH {
		if _, err := exec.LookPath("ssh"); err != nil {
			return AccessResult{Message: "The ssh client isn't installed on this server. Install openssh from the System page (git), then try again."}
		}
		if _, err := os.Stat(p.KeyPath(appID)); err != nil {
			return AccessResult{Message: "This app has no deploy key yet. Generate one first."}
		}
	}
	if _, err := exec.LookPath("git"); err != nil {
		return AccessResult{Message: "git isn't installed on this server. Install it from the System page."}
	}
	_ = os.MkdirAll(p.SSH(), 0o700)
	if err := EnsureAskPass(p); err != nil {
		return AccessResult{Message: "could not prepare git credentials: " + err.Error()}
	}

	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	args := []string{"-c", "credential.helper=", "ls-remote", "--heads", "--", repoURL}
	if method == System {
		args = args[2:] // the server's own credential helper is the point
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(runner.BaseEnv(), Env(p, appID, method, tokenUser, token)...)
	cmd.Dir = "/"
	// git spawns helpers that can outlive it; don't wait on their pipes forever.
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if ctx.Err() != nil {
		return AccessResult{Message: "Timed out reaching the repository. Check the URL and that this server can reach the host."}
	}
	if err != nil {
		return AccessResult{Message: explain(method, text)}
	}
	if branch != "" && !strings.Contains(text, "refs/heads/"+branch+"\n") && !strings.HasSuffix(text, "refs/heads/"+branch) {
		return AccessResult{Message: fmt.Sprintf("Connected, but the branch %q wasn't found in the repository.", branch)}
	}
	return AccessResult{OK: true, Message: "Access works. The repository and branch are reachable."}
}

// AlternateRepoURL is the same repository in the other transport: the SSH address for an
// https one and the https address for an SSH one. It is "" when there is none.
func AlternateRepoURL(raw string) string {
	ref, err := parseRepo(raw)
	if err != nil {
		return ""
	}
	switch ref.scheme {
	case "https", "http":
		u, _ := NormalizeRepoURL(SSH, raw)
		return u
	case "ssh":
		return fmt.Sprintf("https://%s/%s", ref.host, withGitSuffix(ref.path))
	}
	return ""
}

// TestSystemAccess checks a repository with the server's own git access. A server whose
// GitHub access is an SSH key can't read an https address (git asks for a username), and
// one with a stored https login can't use an SSH address, so when the address given fails
// the other form is tried too. It returns the address that worked, or the one given.
func TestSystemAccess(ctx context.Context, p layout.Paths, repoURL, branch string) (AccessResult, string) {
	first := TestAccess(ctx, p, "", System, repoURL, branch, "", "")
	if first.OK {
		return first, repoURL
	}
	alt := AlternateRepoURL(repoURL)
	if alt == "" || alt == repoURL {
		return first, repoURL
	}
	second := TestAccess(ctx, p, "", System, alt, branch, "", "")
	if second.OK {
		second.Message = "Access works over " + alt + ", so that address will be used."
		return second, alt
	}
	// Both failed: the SSH attempt says more about a server that pulls with a key.
	if strings.HasPrefix(alt, "git@") || strings.HasPrefix(alt, "ssh://") {
		return second, repoURL
	}
	return first, repoURL
}

// explain turns git/ssh errors into something a person can act on.
func explain(method Method, out string) string {
	low := strings.ToLower(out)
	if method == System {
		switch {
		case strings.Contains(low, "permission denied (publickey"):
			return "GitHub refused the SSH key of the user deployhelper runs git as (root, keys in /root/.ssh). If you pull as another user, that user's key isn't used: add a key for root (or a deploy key) to the repository."
		case strings.Contains(low, "could not read username"), strings.Contains(low, "authentication failed"),
			strings.Contains(low, "terminal prompts disabled"):
			return "This server has no saved https login for that host, and its SSH key didn't work either."
		}
	}
	switch {
	case strings.Contains(low, "permission denied (publickey"):
		return "The server rejected this deploy key. Add the public key to the repository (GitHub: Settings → Deploy keys → Add deploy key), then test again."
	case strings.Contains(low, "host key verification failed"):
		return "The server's SSH host key changed since it was first seen, so the connection was refused. If that's expected, remove its line from " + "the ssh/known_hosts file in the agent's data folder."
	case strings.Contains(low, "authentication failed"), strings.Contains(low, "could not read username"),
		strings.Contains(low, "invalid username or password"), strings.Contains(low, "http basic: access denied"):
		return "The token was rejected. Check that it hasn't expired and has read access to this repository."
	case strings.Contains(low, "repository not found"), strings.Contains(low, "not found"):
		if method == None {
			return "Repository not found. If it's private, choose SSH deploy key or an access token."
		}
		return "Repository not found. Check the URL, and that the key or token has access to it."
	case strings.Contains(low, "could not resolve host"), strings.Contains(low, "name or service not known"):
		return "Couldn't resolve the host name. Check the URL."
	case out == "":
		return "git failed without a message."
	}
	if len(out) > 400 {
		out = out[:400] + "…"
	}
	return out
}
