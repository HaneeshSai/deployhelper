package ownerauth

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	d, err := sql.Open("sqlite", filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	s, err := Open(d, dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPasswordLifecycle(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)

	if err := s.Check(ctx, "anything at all"); !errors.Is(err, ErrNotSet) {
		t.Fatalf("Check before Set = %v, want ErrNotSet", err)
	}
	if err := s.Set(ctx, "short"); !errors.Is(err, ErrWeak) {
		t.Fatalf("Set(short) = %v, want ErrWeak", err)
	}
	if err := s.Set(ctx, string(make([]byte, 73))); !errors.Is(err, ErrWeak) {
		t.Fatalf("Set(73 bytes) = %v, want ErrWeak", err)
	}
	if err := s.Set(ctx, "a good enough password"); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, "a good enough password"); err != nil {
		t.Errorf("right password: %v", err)
	}
	if err := s.Check(ctx, "a different password"); !errors.Is(err, ErrBadLogin) {
		t.Errorf("wrong password = %v, want ErrBadLogin", err)
	}

	tok, _, err := s.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ValidSession(ctx, tok); !ok {
		t.Fatal("fresh session not valid")
	}
	// Resetting the password signs everyone out.
	if err := s.Set(ctx, "yet another password"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ValidSession(ctx, tok); ok {
		t.Error("session survived a password reset")
	}
	if ok, _ := s.ValidSession(ctx, ""); ok {
		t.Error("empty token accepted")
	}
}
