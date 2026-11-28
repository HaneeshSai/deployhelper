package main

import "testing"

func TestChooseAddr(t *testing.T) {
	cases := []struct {
		env         string
		noAuth, pub bool
		want        string
		wantErr     bool
	}{
		{"", false, false, ":8099", false},
		{"", true, false, "127.0.0.1:8099", false},
		{"", true, true, ":8099", false},
		{"0.0.0.0:9000", false, false, "0.0.0.0:9000", false},
		{"127.0.0.1:9000", true, false, "127.0.0.1:9000", false},
		{"[::1]:9000", true, false, "[::1]:9000", false},
		{"localhost:9000", true, false, "localhost:9000", false},
		{":8099", true, false, "", true},
		{"0.0.0.0:8099", true, false, "", true},
		{"203.0.113.5:8099", true, false, "", true},
		{"0.0.0.0:8099", true, true, "0.0.0.0:8099", false},
		{"nonsense", true, false, "", true},
	}
	for _, c := range cases {
		got, err := chooseAddr(c.env, c.noAuth, c.pub)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("chooseAddr(%q, noAuth=%v, public=%v) = %q, %v; want %q (err=%v)", c.env, c.noAuth, c.pub, got, err, c.want, c.wantErr)
		}
	}
}
