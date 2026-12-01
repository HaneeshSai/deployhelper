package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/gitauth"
	"deployhelper/agent/internal/runner"
	"deployhelper/agent/internal/sysunit"
)

// runDeployScript runs an app's deploy. An adopted checkout belongs to whoever put
// it there, and its .git/config, hooks and package scripts are theirs to edit and
// can all run commands. Deploying it as root would hand that person root, so it
// runs as the folder's owner instead.
func (s *Server) runDeployScript(jobID, script string, a *db.App) runner.Result {
	ctx := context.Background()
	if a.Adoption == nil {
		return s.Runner.RunScript(ctx, jobID, script, "/", append(deployEnv(a), s.gitEnv(a)...))
	}
	if err := checkAdoptedOwner(a); err != nil {
		return s.refuseDeploy(jobID, err)
	}

	var res runner.Result
	if !isRoot() || a.Adoption.OwnerUID == 0 {
		// Nothing to switch to. Git's own ownership check stays on, so a checkout
		// whose .git belongs to somebody else is refused.
		res = s.Runner.RunScript(ctx, jobID, script, "/", append(deployEnv(a), s.gitEnv(a)...))
	} else {
		o := lookupOwner(a.Adoption.OwnerUID, a.Adoption.OwnerGID)
		git, cleanup, err := s.ownerGitEnv(a, o)
		if err != nil {
			return s.refuseDeploy(jobID, fmt.Errorf("could not prepare git access for %s: %w", o.name, err))
		}
		defer cleanup()
		env := append(o.env(), deployEnv(a)...)
		res = s.Runner.RunScriptAs(ctx, jobID, script, "/", append(env, git...), o.cred)
	}

	if res.Err == nil && res.Code == 0 && a.StartCmd != "" && a.Runtime != "static" && sysunit.Exists(a.Name) {
		rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(rctx, "systemctl", "restart", sysunit.UnitName(a.Name)).CombinedOutput(); err != nil {
			log.Printf("restart %s after deploy: %v: %s", a.Name, err, strings.TrimSpace(string(out)))
		}
	}
	return res
}

// refuseDeploy reports why a deploy didn't start, in the deploy's own log.
func (s *Server) refuseDeploy(jobID string, err error) runner.Result {
	log.Printf("deploy refused: %v", err)
	res := s.Runner.RunScript(context.Background(), jobID, "echo "+shellQuote(err.Error())+" >&2; exit 1", "/", nil)
	if res.Err == nil {
		res.Err = err
	}
	return res
}

// checkAdoptedOwner makes sure the folder still belongs to the user it was adopted
// from: a different owner means different people now decide what the deploy runs.
func checkAdoptedOwner(a *db.App) error {
	info, err := os.Stat(a.Workdir)
	if err != nil {
		return fmt.Errorf("%s can't be opened: %w", a.Workdir, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != a.Adoption.OwnerUID {
		return fmt.Errorf("%s has changed owner since it was adopted; remove the app and adopt the folder again", a.Workdir)
	}
	return nil
}

type folderOwner struct {
	name, home string
	cred       *syscall.Credential
}

func lookupOwner(uid, gid int) folderOwner {
	o := folderOwner{name: fmt.Sprintf("user %d", uid), home: "/", cred: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return o // no account behind the number: no home, no extra groups
	}
	o.name, o.home = u.Username, u.HomeDir
	// New files keep the folder's group (www-data, say) if the owner is in it. If not,
	// the deploy gets the account's own group rather than one it has no right to.
	member := false
	if ids, err := u.GroupIds(); err == nil {
		for _, id := range ids {
			if g, err := strconv.ParseUint(id, 10, 32); err == nil {
				o.cred.Groups = append(o.cred.Groups, uint32(g))
				member = member || int(g) == gid
			}
		}
	}
	if g, err := strconv.ParseUint(u.Gid, 10, 32); err == nil && !member {
		o.cred.Gid = uint32(g)
	}
	return o
}

// env is a fresh environment for the owner: none of the agent's variables, which
// can include database passwords.
func (o folderOwner) env() []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	env := []string{"PATH=" + path, "HOME=" + o.home, "USER=" + o.name, "LOGNAME=" + o.name}
	for _, k := range []string{"LANG", "LC_ALL", "TZ"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// ownerGitEnv gives the owner what git needs. A checkout kept on its own remote uses
// the owner's own SSH setup. Otherwise this app's key or token is lent for the length
// of the deploy in a folder only the owner can read, because the agent's data folder
// is closed to everyone but root.
func (s *Server) ownerGitEnv(a *db.App, o folderOwner) ([]string, func(), error) {
	if a.Adoption.KeepRemote {
		return []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new"}, func() {}, nil
	}
	base := ""
	if fi, err := os.Stat("/run"); err == nil && fi.IsDir() {
		base = "/run"
	}
	dir, err := os.MkdirTemp(base, "deployhelper-git-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	lent, err := lendGitFiles(s, a, dir)
	if err == nil {
		for _, p := range append(lent.files, dir) { // the folder last, once it is complete
			if err = os.Lchown(p, int(o.cred.Uid), int(o.cred.Gid)); err != nil {
				break
			}
		}
	}
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return gitauth.EnvWith(lent.askPass, lent.knownHosts, lent.key, gitauth.Method(a.AccessMethod), a.AccessUser, a.AccessToken), cleanup, nil
}

type lentFiles struct {
	askPass, knownHosts, key string
	files                    []string
}

func lendGitFiles(s *Server, a *db.App, dir string) (lentFiles, error) {
	l := lentFiles{askPass: filepath.Join(dir, "git-askpass"), knownHosts: filepath.Join(dir, "known_hosts"), key: filepath.Join(dir, "key")}
	copyFile := func(from, to string, mode os.FileMode, required bool) error {
		b, err := os.ReadFile(from)
		if errors.Is(err, os.ErrNotExist) && !required {
			return nil
		}
		if err != nil {
			return err
		}
		l.files = append(l.files, to)
		return os.WriteFile(to, b, mode)
	}
	if err := copyFile(s.Paths.AskPass(), l.askPass, 0o700, true); err != nil {
		return l, err
	}
	if err := copyFile(s.Paths.KnownHosts(), l.knownHosts, 0o600, false); err != nil {
		return l, err
	}
	if gitauth.Method(a.AccessMethod) == gitauth.SSH {
		if err := copyFile(s.Paths.KeyPath(a.ID), l.key, 0o600, true); err != nil {
			return l, err
		}
	}
	return l, nil
}
