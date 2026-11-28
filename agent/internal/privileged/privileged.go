// Package privileged runs commands with elevated rights. As root it runs them
// directly (optionally as another OS user); otherwise it runs them through
// `sudo -S`, feeding a password the caller collected for this one action. The
// password is never stored or logged.
package privileged

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

var (
	ErrNeedsRoot   = errors.New("this needs root: the agent isn't running as root and no sudo password was given")
	ErrBadPassword = errors.New("incorrect sudo password")
)

func IsRoot() bool { return os.Geteuid() == 0 }

type Options struct {
	// AsUser is the OS user to run as. Empty means root when using sudo, and
	// the agent's own user when the agent is already root.
	AsUser string
	// Password is the sudo password. Ignored when the agent is root.
	Password string
}

// IsBadPassword reports whether sudo's output says the password was wrong.
func IsBadPassword(out string) bool {
	out = strings.ToLower(out)
	for _, s := range []string{"incorrect password", "sorry, try again", "authentication failure", "a password is required"} {
		if strings.Contains(out, s) {
			return true
		}
	}
	return false
}

// Command builds a command that runs name with the requested privileges,
// reading stdin (which may be nil). Nothing is started.
func Command(ctx context.Context, opt Options, stdin io.Reader, name string, args ...string) (*exec.Cmd, error) {
	if IsRoot() {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Stdin = stdin
		if opt.AsUser != "" {
			u, err := user.Lookup(opt.AsUser)
			if err != nil {
				return nil, fmt.Errorf("os user %q not found", opt.AsUser)
			}
			uid, _ := strconv.ParseUint(u.Uid, 10, 32)
			gid, _ := strconv.ParseUint(u.Gid, 10, 32)
			cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
			cmd.Env = append(os.Environ(), "HOME="+u.HomeDir)
		}
		return cmd, nil
	}

	if opt.Password == "" {
		return nil, ErrNeedsRoot
	}
	if _, err := exec.LookPath("sudo"); err != nil {
		return nil, errors.New("sudo isn't installed on this machine")
	}

	// -k ignores any cached credentials, so sudo always reads the password
	// from stdin and never mistakes the payload after it for one.
	sudoArgs := []string{"-S", "-k", "-p", ""}
	if opt.AsUser != "" {
		sudoArgs = append(sudoArgs, "-u", opt.AsUser)
	}
	sudoArgs = append(append(sudoArgs, "--", name), args...)

	cmd := exec.CommandContext(ctx, "sudo", sudoArgs...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var in io.Reader = strings.NewReader(opt.Password + "\n")
	if stdin != nil {
		in = io.MultiReader(in, stdin)
	}
	cmd.Stdin = in
	return cmd, nil
}

// Check verifies a sudo password without doing anything else, so a wrong one
// is reported before a long job starts.
func Check(ctx context.Context, password string) error {
	if IsRoot() {
		return nil
	}
	cmd, err := Command(ctx, Options{Password: password}, nil, "true")
	if err != nil {
		return err
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if IsBadPassword(string(out)) {
		return ErrBadPassword
	}
	return fmt.Errorf("sudo: %s", strings.TrimSpace(string(out)))
}
