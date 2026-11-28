package pgadmin

import (
	"reflect"
	"testing"
)

func TestSplitStatements(t *testing.T) {
	cases := map[string][]string{
		"select 1; select 2":                        {"select 1", "select 2"},
		"select 'a;b'; select 2;":                   {"select 'a;b'", "select 2"},
		`select "a;b" from t; x`:                    {`select "a;b" from t`, "x"},
		"select 1 -- ; not a split\n; select 2":     {"select 1 -- ; not a split", "select 2"},
		"/* a; /* nested; */ still; */ select 1; x": {"/* a; /* nested; */ still; */ select 1", "x"},
		"select 'it''s; ok'; y":                     {"select 'it''s; ok'", "y"},
		`select E'it\'s; ok'; y`:                    {`select E'it\'s; ok'`, "y"},
		"create function f() returns int as $$ begin return 1; end $$ language plpgsql; select f()": {
			"create function f() returns int as $$ begin return 1; end $$ language plpgsql", "select f()"},
		"select $tag$a;b$tag$; z": {"select $tag$a;b$tag$", "z"},
		"select $1; select $2":    {"select $1", "select $2"},
		"  ;;  ":                  nil,
		"begin; insert into t values (1); commit;": {"begin", "insert into t values (1)", "commit"},
	}
	for in, want := range cases {
		if got := splitStatements(in); !reflect.DeepEqual(got, want) {
			t.Errorf("splitStatements(%q)\n got  %q\n want %q", in, got, want)
		}
	}
}
