package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSPAHandler(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>console</html>"), 0o644)
	os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log(1)"), 0o644)
	secret := filepath.Join(filepath.Dir(dir), "secret.txt")
	os.WriteFile(secret, []byte("TOP SECRET"), 0o644)
	defer os.Remove(secret)

	h := spaHandler(dir)
	get := func(method, p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
		return rec
	}

	for _, page := range []string{"/", "/apps", "/apps/49f44977-a72f", "/databases", "/terminal", "/apps/"} {
		if rec := get("GET", page); rec.Code != 200 || !strings.Contains(rec.Body.String(), "console") {
			t.Errorf("%s: got %d %q, want the console", page, rec.Code, rec.Body.String())
		}
	}
	if rec := get("GET", "/assets/app.js"); rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Errorf("a real asset must be served as itself: %d %q", rec.Code, rec.Body.String())
	}
	// A broken script path must fail loudly, not come back as HTML.
	for _, missing := range []string{"/assets/gone.js", "/favicon.ico", "/x.css"} {
		if rec := get("GET", missing); rec.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", missing, rec.Code)
		}
	}
	if rec := get("GET", "/apps"); rec.Header().Get("Cache-Control") != "no-cache" {
		t.Error("the console's entry page must not be cached, or upgrades wouldn't show")
	}
	// Nothing outside the console's folder may be reachable.
	for _, evil := range []string{"/../secret.txt", "/%2e%2e/secret.txt", "/assets/../../secret.txt", "//../secret.txt"} {
		if rec := get("GET", evil); strings.Contains(rec.Body.String(), "TOP SECRET") {
			t.Errorf("%s leaked a file from outside the web folder", evil)
		}
	}
	if rec := get("POST", "/apps"); rec.Code == 200 && strings.Contains(rec.Body.String(), "console") {
		t.Error("only GET and HEAD are served pages")
	}
}
