package privileged

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSudo puts a stand-in `sudo` first on PATH that mimics the flags we use:
// it reads one line as the password, rejects anything but "secret", then runs
// the command with the rest of stdin. It records the -u user it was given.
func fakeSudo(t *testing.T) (record string) {
	t.Helper()
	if IsRoot() {
		t.Skip("the sudo path is only used when not root")
	}
	dir := t.TempDir()
	record = filepath.Join(dir, "user")
	script := `#!/bin/bash
while [[ $1 == -* ]]; do
  case $1 in
    -u) echo "$2" > "` + record + `"; shift 2 ;;
    -p) shift 2 ;;
    --) shift; break ;;
    *) shift ;;
  esac
done
IFS= read -r pw
if [[ $pw != "secret" ]]; then
  echo "Sorry, try again." >&2
  echo "sudo: 3 incorrect password attempts" >&2
  exit 1
fi
exec "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return record
}

func TestCommandFeedsPasswordThenPayload(t *testing.T) {
	record := fakeSudo(t)
	cmd, err := Command(context.Background(), Options{AsUser: "postgres", Password: "secret"},
		strings.NewReader("payload line\n"), "cat")
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if string(out) != "payload line\n" {
		t.Errorf("payload was %q; the password line must not leak into the command's stdin", out)
	}
	if u, _ := os.ReadFile(record); strings.TrimSpace(string(u)) != "postgres" {
		t.Errorf("sudo was asked to run as %q, want postgres", u)
	}
}

func TestCommandNeedsPasswordWhenNotRoot(t *testing.T) {
	if IsRoot() {
		t.Skip("root runs directly")
	}
	if _, err := Command(context.Background(), Options{}, nil, "true"); !errors.Is(err, ErrNeedsRoot) {
		t.Errorf("got %v, want ErrNeedsRoot", err)
	}
}

func TestCheck(t *testing.T) {
	fakeSudo(t)
	if err := Check(context.Background(), "secret"); err != nil {
		t.Errorf("right password: %v", err)
	}
	if err := Check(context.Background(), "nope"); !errors.Is(err, ErrBadPassword) {
		t.Errorf("wrong password: got %v, want ErrBadPassword", err)
	}
}

func TestIsBadPassword(t *testing.T) {
	for _, s := range []string{"Sorry, try again.", "sudo: 3 incorrect password attempts", "sudo: a password is required"} {
		if !IsBadPassword(s) {
			t.Errorf("%q should count as a bad password", s)
		}
	}
	if IsBadPassword("sudo: command not found") {
		t.Error("unrelated errors are not bad passwords")
	}
}
