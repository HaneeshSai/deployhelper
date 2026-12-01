package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/ownerauth"
)

func TestPasswdSetsTheOwnerPasswordFromStdin(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	t.Setenv("DEPLOYHELPER_DATA_DIR", data)
	t.Setenv("DEPLOYHELPER_APPS_DIR", filepath.Join(t.TempDir(), "apps"))

	var out bytes.Buffer
	if code := runPasswd([]string{"--stdin"}, strings.NewReader("correct horse battery\n"), &out); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}

	d, err := db.Open(filepath.Join(data, "deployhelper.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	o, err := ownerauth.Open(d.DB, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Check(context.Background(), "correct horse battery"); err != nil {
		t.Errorf("password not stored: %v", err)
	}

	out.Reset()
	if code := runPasswd([]string{"--stdin"}, strings.NewReader("tiny\n"), &out); code == 0 {
		t.Error("a 4-character password was accepted")
	}
	if !strings.Contains(out.String(), "characters") {
		t.Errorf("no explanation for a weak password: %q", out.String())
	}
}
