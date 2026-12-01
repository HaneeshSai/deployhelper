package api

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const handCaddyfile = `{
	email me@example.com
}

# the blog
blog.example.com {
	root * /var/www/blog
	file_server
}

api.example.com {
	reverse_proxy localhost:4000
}
`

type scanReply struct {
	Installed bool   `json:"installed"`
	Content   string `json:"content"`
	Sites     []struct {
		Kind      string   `json:"kind"`
		Head      string   `json:"head"`
		Raw       string   `json:"raw"`
		Managed   bool     `json:"managed"`
		Upstreams []string `json:"upstreams"`
		Features  []string `json:"features"`
		App       string   `json:"app"`
	} `json:"sites"`
	Valid *bool `json:"valid"`
}

func scan(t *testing.T, s *Server) scanReply {
	t.Helper()
	code, raw := do(t, s.handleCaddyScan, "POST", `{"sudoPassword":"secret"}`, nil)
	if code != 200 {
		t.Fatalf("scan: %d %s", code, raw)
	}
	var out scanReply
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("scan body: %v\n%s", err, raw)
	}
	return out
}

func TestCaddyPageShowsHandWrittenSitesAndMapsThemToApps(t *testing.T) {
	s, caddyfile := siteServer(t)
	os.WriteFile(caddyfile, []byte(handCaddyfile), 0o644)
	api := newApp(t, s, "my-api", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 4000 WHERE id = ?`, api.ID)

	got := scan(t, s)
	if !got.Installed || got.Valid == nil || !*got.Valid {
		t.Fatalf("scan = %+v", got)
	}
	if len(got.Sites) != 3 {
		t.Fatalf("found %d blocks, want 3 (options, blog, api)", len(got.Sites))
	}
	if got.Sites[0].Kind != "global" {
		t.Errorf("first block kind = %s", got.Sites[0].Kind)
	}
	blog, apiSite := got.Sites[1], got.Sites[2]
	if blog.Head != "blog.example.com" || !strings.Contains(strings.Join(blog.Features, ","), "static") {
		t.Errorf("blog = %+v", blog)
	}
	if apiSite.App != "my-api" {
		t.Errorf("api.example.com proxies :4000, which is my-api's port; app hint = %q", apiSite.App)
	}
}

func TestEditingAndRemovingASiteLeavesTheRestOfTheFileAlone(t *testing.T) {
	s, caddyfile := siteServer(t)
	os.WriteFile(caddyfile, []byte(handCaddyfile), 0o644)
	blog := scan(t, s).Sites[1]

	edit, _ := json.Marshal(map[string]string{
		"original": blog.Raw, "sudoPassword": "secret",
		"text": "blog.example.com {\n\treverse_proxy localhost:2368\n}",
	})
	if code, raw := do(t, s.handleCaddyEditBlock, "POST", string(edit), nil); code != 200 {
		t.Fatalf("edit: %d %s", code, raw)
	}
	file, _ := os.ReadFile(caddyfile)
	got := string(file)
	if !strings.Contains(got, "reverse_proxy localhost:2368") || strings.Contains(got, "/var/www/blog") {
		t.Errorf("block not replaced:\n%s", got)
	}
	if !strings.Contains(got, "email me@example.com") || !strings.Contains(got, "reverse_proxy localhost:4000") {
		t.Errorf("neighbouring blocks changed:\n%s", got)
	}
	// A backup of the previous file was kept.
	if entries, _ := os.ReadDir(s.Paths.Backups()); len(entries) == 0 {
		t.Error("no backup of the Caddyfile was kept")
	}

	// Remove the api site.
	api := scan(t, s).Sites[2]
	del, _ := json.Marshal(map[string]string{"original": api.Raw, "sudoPassword": "secret"})
	if code, raw := do(t, s.handleCaddyDeleteBlock, "POST", string(del), nil); code != 200 {
		t.Fatalf("delete: %d %s", code, raw)
	}
	file, _ = os.ReadFile(caddyfile)
	if strings.Contains(string(file), "api.example.com") {
		t.Errorf("site not removed:\n%s", file)
	}
}

func TestCaddyRefusalKeepsTheOldFile(t *testing.T) {
	s, caddyfile := siteServer(t)
	os.WriteFile(caddyfile, []byte(handCaddyfile), 0o644)
	blog := scan(t, s).Sites[1]

	// The stand-in caddy rejects fail.example.com the way real Caddy rejects a duplicate.
	bad, _ := json.Marshal(map[string]string{
		"original": blog.Raw, "sudoPassword": "secret", "text": "fail.example.com {\n\trespond hi\n}",
	})
	code, raw := do(t, s.handleCaddyEditBlock, "POST", string(bad), nil)
	if code != 400 || !strings.Contains(raw, "ambiguous site definition") {
		t.Fatalf("a rejected edit should explain why: %d %s", code, raw)
	}
	if file, _ := os.ReadFile(caddyfile); string(file) != handCaddyfile {
		t.Errorf("a rejected edit changed the file:\n%s", file)
	}
}

func TestCaddyEditsRefuseManagedSitesStaleTextAndWrongPasswords(t *testing.T) {
	s, caddyfile := siteServer(t)
	web := newApp(t, s, "shop", "https://github.com/a/b", "none", "", "")
	s.DB.Exec(`UPDATE apps SET port = 5100 WHERE id = ?`, web.ID)
	if code, raw := putSite(t, s, web.ID, `{"mode":"proxy","domains":["shop.example.com"]}`); code != 200 {
		t.Fatalf("publish: %d %s", code, raw)
	}
	sc := scan(t, s)
	var managed, hand string
	for _, st := range sc.Sites {
		if st.Managed {
			managed = st.Raw
			if st.App != "shop" {
				t.Errorf("managed site should map to its app, got %q", st.App)
			}
		} else if st.Head == "n8n.example.com" {
			hand = st.Raw
		}
	}
	if managed == "" || hand == "" {
		t.Fatalf("scan = %+v", sc)
	}

	body := func(m map[string]string) string { b, _ := json.Marshal(m); return string(b) }
	if code, raw := do(t, s.handleCaddyDeleteBlock, "POST", body(map[string]string{"original": managed, "sudoPassword": "secret"}), nil); code != 400 || !strings.Contains(raw, "managed by an app") {
		t.Errorf("deleting a managed site: %d %s", code, raw)
	}
	if code, raw := do(t, s.handleCaddyDeleteBlock, "POST", body(map[string]string{"original": hand, "sudoPassword": "wrong"}), nil); code != 403 {
		t.Errorf("wrong sudo password: %d %s", code, raw)
	}
	// The file changed under the editor: the stale block text is refused.
	os.WriteFile(caddyfile, []byte(strings.Replace(mustRead(t, caddyfile), "5678", "9999", 1)), 0o644)
	if code, raw := do(t, s.handleCaddyDeleteBlock, "POST", body(map[string]string{"original": hand, "sudoPassword": "secret"}), nil); code != 400 || !strings.Contains(raw, "changed since") {
		t.Errorf("stale delete: %d %s", code, raw)
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAddingASiteAndRestoringABackup(t *testing.T) {
	s, caddyfile := siteServer(t)
	orig := mustRead(t, caddyfile)

	add, _ := json.Marshal(map[string]string{"sudoPassword": "secret", "text": "new.example.com {\n\trespond \"hello\"\n}"})
	if code, raw := do(t, s.handleCaddyAddBlock, "POST", string(add), nil); code != 200 {
		t.Fatalf("add: %d %s", code, raw)
	}
	if got := mustRead(t, caddyfile); !strings.HasPrefix(got, orig) || !strings.Contains(got, "new.example.com") {
		t.Errorf("add changed existing text or didn't add:\n%s", got)
	}
	// Two blocks in one go are refused.
	two, _ := json.Marshal(map[string]string{"sudoPassword": "secret", "text": "a.example.com {\n}\n\nb.example.com {\n}"})
	if code, _ := do(t, s.handleCaddyAddBlock, "POST", string(two), nil); code != 400 {
		t.Errorf("two blocks at once: %d", code)
	}

	code, raw := do(t, s.handleCaddyBackups, "GET", "", nil)
	var backups []struct{ Name string }
	_ = json.Unmarshal([]byte(raw), &backups)
	if code != 200 || len(backups) == 0 {
		t.Fatalf("backups: %d %s", code, raw)
	}
	restore, _ := json.Marshal(map[string]string{"sudoPassword": "secret", "name": backups[0].Name})
	if code, raw := do(t, s.handleCaddyRestore, "POST", string(restore), nil); code != 200 {
		t.Fatalf("restore: %d %s", code, raw)
	}
	if got := mustRead(t, caddyfile); got != orig {
		t.Errorf("restore didn't bring the old file back:\n%s", got)
	}
	// A path-like backup name is not accepted.
	evil, _ := json.Marshal(map[string]string{"sudoPassword": "secret", "name": "../../etc/passwd"})
	if code, _ := do(t, s.handleCaddyRestore, "POST", string(evil), nil); code != 400 {
		t.Errorf("path in backup name: %d", code)
	}
}

func TestSavingTheWholeFileNeedsTheTextItWasLoadedAs(t *testing.T) {
	s, caddyfile := siteServer(t)
	cur := mustRead(t, caddyfile)
	save := func(base, text string) (int, string) {
		b, _ := json.Marshal(map[string]string{"sudoPassword": "secret", "base": base, "text": text})
		return do(t, s.handleCaddySaveFile, "POST", string(b), nil)
	}
	if code, raw := save("not what is on disk", "x.example.com {\n}\n"); code != 400 || !strings.Contains(raw, "changed since") {
		t.Errorf("stale save: %d %s", code, raw)
	}
	if code, raw := save(cur, cur+"\nextra.example.com {\n\trespond ok\n}\n"); code != 200 {
		t.Fatalf("save: %d %s", code, raw)
	}
	if !strings.Contains(mustRead(t, caddyfile), "extra.example.com") {
		t.Error("whole-file save didn't write")
	}
}
