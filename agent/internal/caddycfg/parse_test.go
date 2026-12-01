package caddycfg

import (
	"strings"
	"testing"
)

const scanFixture = `{
	email admin@example.com
}

(security) {
	header {
		-Server
		Strict-Transport-Security "max-age=31536000"
	}
}

# main site
example.com, www.example.com {
	import security
	encode gzip
	root * /var/www/example
	try_files {path} /index.html
	file_server
}

api.example.com {
	reverse_proxy localhost:4000 localhost:4001 {
		health_uri /health
	}
}

old.example.com {
	redir https://example.com{uri} permanent
}

# BEGIN deployhelper managed sites (generated; edits between these markers are overwritten)
# app: shop
shop.example.com {
    reverse_proxy localhost:3001
}
# END deployhelper managed sites
`

func TestParseFindsEveryTopLevelBlock(t *testing.T) {
	bs := Parse(scanFixture)
	if len(bs) != 6 {
		for _, b := range bs {
			t.Logf("%s %q", b.Kind, b.Head)
		}
		t.Fatalf("got %d blocks, want 6", len(bs))
	}
	want := []struct {
		kind, head string
		managed    bool
	}{
		{KindGlobal, "", false},
		{KindSnippet, "(security)", false},
		{KindSite, "example.com, www.example.com", false},
		{KindSite, "api.example.com", false},
		{KindSite, "old.example.com", false},
		{KindSite, "shop.example.com", true},
	}
	for i, w := range want {
		b := bs[i]
		if b.Kind != w.kind || b.Head != w.head || b.Managed != w.managed {
			t.Errorf("block %d = {%s %q managed=%v}, want %+v", i, b.Kind, b.Head, b.Managed, w)
		}
	}
	// Braces inside placeholders and header blocks don't confuse the scanner.
	if !strings.Contains(bs[2].Raw, "try_files {path} /index.html") || !strings.HasSuffix(bs[2].Raw, "}") {
		t.Errorf("site 3 raw = %q", bs[2].Raw)
	}
	// The comment directly above a block belongs to it.
	if !strings.HasPrefix(bs[2].Raw, "# main site\n") {
		t.Errorf("attached comment missing: %q", bs[2].Raw)
	}
}

func TestParseDescribesWhatSitesDo(t *testing.T) {
	bs := Parse(scanFixture)
	site, api, old, shop := bs[2], bs[3], bs[4], bs[5]
	if got := strings.Join(site.Roots, ","); got != "/var/www/example" {
		t.Errorf("roots = %q", got)
	}
	if !contains(site.Features, "static") {
		t.Errorf("static site features = %v", site.Features)
	}
	if got := strings.Join(api.Upstreams, ","); got != "localhost:4000,localhost:4001" {
		t.Errorf("upstreams = %q", got)
	}
	if !contains(old.Features, "redirect") || len(old.Redirects) != 1 || !strings.HasPrefix(old.Redirects[0], "https://example.com") {
		t.Errorf("redirect site = %+v", old)
	}
	if !contains(shop.Features, "proxy") || shop.Upstreams[0] != "localhost:3001" {
		t.Errorf("managed site = %+v", shop)
	}
	if got := strings.Join(site.Addresses, "|"); got != "example.com|www.example.com" {
		t.Errorf("addresses = %q", got)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestReplaceAndRemoveOnlyTouchTheChosenBlock(t *testing.T) {
	bs := Parse(scanFixture)
	api := bs[3]

	next, err := ReplaceBlock(scanFixture, api.Raw, "api.example.com {\n\treverse_proxy localhost:5000\n}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(next, "localhost:5000") || strings.Contains(next, "localhost:4000") {
		t.Errorf("replace did not swap the block:\n%s", next)
	}
	// everything else is byte-for-byte the same
	for _, keep := range []string{bs[0].Raw, bs[1].Raw, bs[2].Raw, bs[4].Raw, bs[5].Raw} {
		if !strings.Contains(next, keep) {
			t.Errorf("a neighbouring block changed: %q", keep)
		}
	}

	gone, err := RemoveBlock(scanFixture, api.Raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gone, "api.example.com") || strings.Contains(gone, "\n\n\n") {
		t.Errorf("remove left a mess:\n%s", gone)
	}
	if len(Parse(gone)) != 5 {
		t.Errorf("after removing one block there should be 5, got %d", len(Parse(gone)))
	}
}

func TestManagedBlocksAreNotEditedByHand(t *testing.T) {
	shop := Parse(scanFixture)[5]
	if _, err := ReplaceBlock(scanFixture, shop.Raw, "shop.example.com {\n}"); err == nil || !strings.Contains(err.Error(), "managed by an app") {
		t.Errorf("replace on a managed block: %v", err)
	}
	if _, err := RemoveBlock(scanFixture, shop.Raw); err == nil {
		t.Error("remove on a managed block should fail")
	}
}

func TestStaleEditsAreRefused(t *testing.T) {
	api := Parse(scanFixture)[3]
	changed := strings.Replace(scanFixture, "localhost:4000", "localhost:9999", 1)
	if _, err := ReplaceBlock(changed, api.Raw, "x.example.com {\n}"); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Errorf("stale edit: %v", err)
	}
}

func TestCheckSingleBlock(t *testing.T) {
	good := "a.example.com {\n\trespond \"hi\"\n}\n"
	if err := CheckSingleBlock(good); err != nil {
		t.Errorf("good block refused: %v", err)
	}
	for name, bad := range map[string]string{
		"two blocks":    good + "\nb.example.com {\n}\n",
		"trailing text": good + "reverse_proxy :3000\n",
		"no braces":     "a.example.com\nrespond hi\n",
		"empty":         "",
	} {
		if err := CheckSingleBlock(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestBracelessSingleSiteIsShownButNotEditedByBlock(t *testing.T) {
	file := "example.com\nreverse_proxy localhost:3000\n"
	bs := Parse(file)
	if len(bs) != 1 || !bs[0].Braceless || bs[0].Addresses[0] != "example.com" {
		t.Fatalf("parse = %+v", bs)
	}
	if _, err := RemoveBlock(file, bs[0].Raw); err == nil {
		t.Error("removing a braceless site should be refused")
	}
}

func TestAppendBlockKeepsExistingTextAndSpacing(t *testing.T) {
	got := AppendBlock("a.com {\n}\n", "b.com {\n\trespond hi\n}")
	if got != "a.com {\n}\n\nb.com {\n\trespond hi\n}\n" {
		t.Errorf("append = %q", got)
	}
	if got := AppendBlock("", "b.com {\n}"); got != "b.com {\n}\n" {
		t.Errorf("append to empty = %q", got)
	}
}
