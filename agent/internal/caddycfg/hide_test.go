package caddycfg

import (
	"strings"
	"testing"
)

// Only a site served straight from its checkout hides files; an ordinary site's block
// must stay exactly as it was, so upgrading never changes a working site.
func TestOnlyASiteServedFromItsCheckoutHidesSecrets(t *testing.T) {
	s := Site{App: "x", Domains: []string{"x.example.com"}, Mode: ModeStatic, Root: "/srv/x/dist"}
	plain, err := Block(s)
	if err != nil || strings.Contains(plain, "hide") {
		t.Errorf("%v\n%s", err, plain)
	}
	s.HideSecrets = true
	if got, _ := Block(s); !strings.Contains(got, "hide .git .env .env.*") {
		t.Errorf("secrets are served:\n%s", got)
	}
}
