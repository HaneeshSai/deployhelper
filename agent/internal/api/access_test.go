package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deployhelper/agent/internal/gittest"
)

func do(t *testing.T, h http.HandlerFunc, method, body string, path map[string]string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/x", strings.NewReader(body))
	for k, v := range path {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec.Code, rec.Body.String()
}

func createApp(t *testing.T, s *Server, body string) (int, map[string]any, string) {
	t.Helper()
	code, raw := do(t, s.handleCreateApp, "POST", body, nil)
	var out map[string]any
	_ = json.Unmarshal([]byte(raw), &out)
	return code, out, raw
}

func TestCreateAppValidationAndManagedFolders(t *testing.T) {
	s := newDeployServer(t)

	bad := map[string]string{
		"path traversal in name": `{"name":"../etc","repoUrl":"https://github.com/a/b","startCmd":"x"}`,
		"uppercase name":         `{"name":"Shop","repoUrl":"https://github.com/a/b","startCmd":"x"}`,
		"git option as url":      `{"name":"a","repoUrl":"--upload-pack=id","startCmd":"x"}`,
		"ext transport":          `{"name":"a","repoUrl":"ext::sh -c id","startCmd":"x"}`,
		"shell in branch":        `{"name":"a","repoUrl":"https://github.com/a/b","branch":"main;id","startCmd":"x"}`,
		"token without a token":  `{"name":"a","repoUrl":"https://github.com/a/b","accessMethod":"token","startCmd":"x"}`,
		"token over plain http":  `{"name":"a","repoUrl":"http://example.com/a/b","accessMethod":"token","accessToken":"t","startCmd":"x"}`,
		"folder inside data dir": `{"name":"a","repoUrl":"https://github.com/a/b","workdir":"` + s.Paths.Keys() + `","startCmd":"x"}`,
		"relative folder":        `{"name":"a","repoUrl":"https://github.com/a/b","workdir":"apps/a","startCmd":"x"}`,
		"no start command":       `{"name":"a","repoUrl":"https://github.com/a/b"}`,
	}
	for name, body := range bad {
		if code, _, raw := createApp(t, s, body); code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400 (%s)", name, code, raw)
		}
	}

	// Public repo: managed folder <apps>/<name>/repo is created, no key.
	code, app, raw := createApp(t, s, `{"name":"shop","repoUrl":"https://github.com/acme/shop","startCmd":"npm start"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, raw)
	}
	want := filepath.Join(s.Paths.Apps, "shop", "repo")
	if app["workdir"] != want {
		t.Errorf("workdir %v, want %s", app["workdir"], want)
	}
	if fi, err := os.Stat(want); err != nil || !fi.IsDir() {
		t.Errorf("managed folder not created: %v", err)
	}
	if code, _, _ := createApp(t, s, `{"name":"shop","repoUrl":"https://github.com/acme/shop","startCmd":"x"}`); code != http.StatusConflict {
		t.Errorf("duplicate name: got %d, want 409", code)
	}

	// SSH: a deploy key is generated, the https URL becomes an ssh URL.
	code, app, raw = createApp(t, s, `{"name":"blog","repoUrl":"https://github.com/acme/blog","accessMethod":"ssh","startCmd":"x"}`)
	if code != http.StatusCreated || app["repoUrl"] != "git@github.com:acme/blog.git" {
		t.Fatalf("ssh create: %d %s", code, raw)
	}
	if _, err := os.Stat(s.Paths.KeyPath(app["id"].(string))); err != nil {
		t.Errorf("deploy key not written: %v", err)
	}

	// Token: stored, converted to https, and never sent back to the browser.
	code, _, raw = createApp(t, s, `{"name":"api","repoUrl":"git@github.com:acme/api.git","accessMethod":"token","accessToken":"ghp_supersecret","startCmd":"x"}`)
	if code != http.StatusCreated {
		t.Fatalf("token create: %d %s", code, raw)
	}
	if strings.Contains(raw, "ghp_supersecret") {
		t.Errorf("the token was returned to the browser: %s", raw)
	}
	if !strings.Contains(raw, `"repoUrl":"https://github.com/acme/api.git"`) || !strings.Contains(raw, `"hasToken":true`) {
		t.Errorf("token app not normalised: %s", raw)
	}
}

func TestAccessEndpoints(t *testing.T) {
	s := newDeployServer(t)
	_, app, _ := createApp(t, s, `{"name":"blog","repoUrl":"https://github.com/acme/blog","accessMethod":"ssh","startCmd":"x"}`)
	id := app["id"].(string)
	path := map[string]string{"id": id}

	code, raw := do(t, s.handleGetAccess, "GET", "", path)
	var info accessInfo
	json.Unmarshal([]byte(raw), &info)
	if code != 200 || info.Key == nil || !strings.HasPrefix(info.Key.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("get access: %d %s", code, raw)
	}
	before := info.Key.PublicKey

	_, raw = do(t, s.handleRegenerateKey, "POST", "", path)
	if strings.Contains(raw, before) {
		t.Error("regenerating must produce a different key")
	}

	// Switching to a token forgets the deploy key and needs a token.
	if code, _ := do(t, s.handleSetAccess, "PUT", `{"method":"token"}`, path); code != http.StatusBadRequest {
		t.Errorf("token method without a token: got %d, want 400", code)
	}
	code, raw = do(t, s.handleSetAccess, "PUT", `{"method":"token","token":"tok123","tokenUser":"ci-bot"}`, path)
	if code != 200 || strings.Contains(raw, "tok123") {
		t.Fatalf("set token: %d %s", code, raw)
	}
	if _, err := os.Stat(s.Paths.KeyPath(id)); !os.IsNotExist(err) {
		t.Error("leaving ssh should delete the deploy key")
	}
	// Updating other fields keeps the stored token.
	if code, _ := do(t, s.handleSetAccess, "PUT", `{"method":"token","tokenUser":"other"}`, path); code != 200 {
		t.Errorf("keeping the stored token: got %d", code)
	}
	a, _ := s.DB.GetApp(id)
	if a.AccessToken != "tok123" || a.AccessUser != "other" {
		t.Errorf("stored token/user: %q %q", a.AccessToken, a.AccessUser)
	}
	// Back to public forgets the token.
	do(t, s.handleSetAccess, "PUT", `{"method":"none"}`, path)
	if a, _ := s.DB.GetApp(id); a.AccessToken != "" || a.HasToken {
		t.Error("switching to public must forget the token")
	}
	if code, _ := do(t, s.handleRegenerateKey, "POST", "", path); code != http.StatusConflict {
		t.Errorf("regenerate on a non-ssh app: got %d, want 409", code)
	}
}

func TestTestAccessEndpoint(t *testing.T) {
	s := newDeployServer(t)
	root := t.TempDir()
	gittest.BareRepo(t, root)
	srv := gittest.TokenServer(t, root, "ci-bot", "good-token")

	a := newApp(t, s, "shop", srv.URL+"/repo.git", "token", "ci-bot", "good-token")
	code, raw := do(t, s.handleTestAccess, "POST", "", map[string]string{"id": a.ID})
	var res struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	json.Unmarshal([]byte(raw), &res)
	if code != 200 || !res.OK {
		t.Fatalf("good token: %d %s", code, raw)
	}
	s.DB.SetAppAccess(a.ID, a.RepoURL, "token", "ci-bot", ptr("nope"))
	_, raw = do(t, s.handleTestAccess, "POST", "", map[string]string{"id": a.ID})
	json.Unmarshal([]byte(raw), &res)
	if res.OK || !strings.Contains(res.Message, "token was rejected") {
		t.Errorf("bad token: %s", raw)
	}
}

func ptr(s string) *string { return &s }
