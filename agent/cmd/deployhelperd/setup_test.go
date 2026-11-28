package main

import (
	"os"
	"reflect"
	"testing"
)

func TestParseTools(t *testing.T) {
	cases := map[string][]string{
		"git,caddy,node,postgres": {"git", "caddy", "node", "postgres"},
		" Git , caddy ,, git":     {"git", "caddy"},
		"none":                    nil,
		"":                        nil,
		"node":                    {"node"},
	}
	for in, want := range cases {
		if got := parseTools(in); !reflect.DeepEqual(got, want) {
			t.Errorf("parseTools(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSetupRefusesToRunWithoutRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	if code := runSetup([]string{"--tools", "none"}); code != 1 {
		t.Errorf("setup must refuse to run as a normal user, exit code %d", code)
	}
}
