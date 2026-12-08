package pgadmin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"deployhelper/agent/internal/privileged"
)

// cluster starts a throwaway trust-auth PostgreSQL in a temp dir and returns
// its superuser URL plus the env psql needs to reach it.
func cluster(t *testing.T) (url string, env []string) {
	t.Helper()
	if _, err := exec.LookPath("initdb"); err != nil {
		matches, _ := filepath.Glob("/usr/lib/postgresql/*/bin")
		if len(matches) == 0 {
			t.Skip("PostgreSQL server binaries not available")
		}
		t.Setenv("PATH", matches[len(matches)-1]+":"+os.Getenv("PATH"))
	}
	for _, bin := range []string{"initdb", "pg_ctl", "psql"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not available", bin)
		}
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	if out, err := exec.Command("initdb", "-D", data, "-U", "dh_test", "--auth=trust").CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v\n%s", err, out)
	}
	conf := fmt.Sprintf("\nport = %d\nlisten_addresses = '127.0.0.1'\nunix_socket_directories = ''\n", port)
	f, err := os.OpenFile(filepath.Join(data, "postgresql.conf"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(conf)
	f.Close()

	if out, err := exec.Command("pg_ctl", "-D", data, "-l", filepath.Join(dir, "log"), "-w", "start").CombinedOutput(); err != nil {
		t.Fatalf("pg_ctl start: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command("pg_ctl", "-D", data, "-m", "immediate", "stop").Run() })

	url = fmt.Sprintf("postgres://dh_test@127.0.0.1:%d/postgres?sslmode=disable", port)
	env = []string{"PGHOST=127.0.0.1", fmt.Sprintf("PGPORT=%d", port), "PGUSER=dh_test"}
	return url, env
}

func TestBootstrapEnforcesPasswordsAndManagesDatabases(t *testing.T) {
	superURL, env := cluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	adminURL, err := Bootstrap(ctx, BootstrapOptions{Env: env, AsSelf: true})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	// pg_hba must now demand the password for the admin role even though the
	// cluster was trust-auth: prove a wrong password is rejected.
	bad := strings.Replace(adminURL, ":", ":x", 2) // corrupts the password
	if cfg, err := pgx.ParseConfig(bad); err == nil {
		cfg.Password = "wrong"
		if c, err := pgx.ConnectConfig(ctx, cfg); err == nil {
			c.Close(ctx)
			t.Fatal("wrong password was accepted; pg_hba rules were not applied")
		}
	}

	// Running it again must work and re-key the role.
	if _, err := Bootstrap(ctx, BootstrapOptions{Env: env, AsSelf: true}); err != nil {
		t.Fatalf("second bootstrap: %v", err)
	}
	adminURL, _ = Bootstrap(ctx, BootstrapOptions{Env: env, AsSelf: true})

	m, err := New(adminURL, []string{"keepme"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := m.Status(ctx)
	if err != nil || st.Version == "" {
		t.Fatalf("status: %v %+v", err, st)
	}
	// Harden template1 the way many servers are (public owned by the superuser, CREATE taken
	// from everyone): an app database copied from it must still let its own user migrate.
	tpl, err := pgx.Connect(ctx, strings.Replace(superURL, "/postgres?", "/template1?", 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tpl.Exec(ctx, "ALTER SCHEMA public OWNER TO dh_test; REVOKE ALL ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatal(err)
	}
	tpl.Close(ctx)

	// One-click app database.
	creds, err := m.Provision(ctx, "shop")
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if !strings.HasPrefix(creds.URL, "postgres://shop:") || creds.Database != "shop" {
		t.Fatalf("unexpected credentials: %+v", creds)
	}
	// The new app role can log in over TCP with its password, and owns its database.
	appConn, err := pgx.Connect(ctx, creds.URL+"?sslmode=disable")
	if err != nil {
		t.Fatalf("app role login: %v", err)
	}
	if _, err := appConn.Exec(ctx, "CREATE TABLE owned_by_app (id int)"); err != nil {
		t.Fatalf("app role should own its database: %v", err)
	}
	appConn.Close(ctx)

	dbs, err := m.ListDatabases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, d := range dbs {
		if d.Name == "shop" && d.Owner == "shop" {
			found = true
		}
	}
	if !found {
		t.Errorf("shop not listed with owner shop: %+v", dbs)
	}

	// Create a table through the UI path, then read it back.
	sql, err := m.CreateTable(ctx, "shop", "public", "products", []ColumnDef{
		{Name: "id", Type: "bigserial", PrimaryKey: true},
		{Name: "name", Type: "text", NotNull: true},
		{Name: "price", Type: "numeric", Default: "0"},
	})
	if err != nil || !strings.Contains(sql, "PRIMARY KEY") {
		t.Fatalf("create table: %v\n%s", err, sql)
	}
	res, err := m.Query(ctx, "shop", "INSERT INTO products(name, price) VALUES ('tea', 3.5), ('cake', 5); SELECT name, price FROM products ORDER BY id; SELECT nope FROM products", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 || res[0].RowCount != 2 || len(res[1].Rows) != 2 || *res[1].Rows[0][0] != "tea" {
		t.Fatalf("multi-statement results wrong: %+v", res)
	}
	if res[2].Error == "" {
		t.Error("the failing statement should carry an error")
	}

	rows, err := m.Rows(ctx, "shop", "public", "products", RowsOptions{Limit: 1, Sort: "name"})
	if err != nil || rows.Total != 2 || len(rows.Rows) != 1 || *rows.Rows[0][1] != "cake" {
		t.Fatalf("rows: %v %+v", err, rows)
	}
	if _, err := m.Rows(ctx, "shop", "public", "products", RowsOptions{Sort: `id"; drop table products; --`}); err == nil {
		t.Error("a hostile sort column must be rejected")
	}

	info, err := m.TableInfo(ctx, "shop", "public", "products")
	if err != nil || len(info.Columns) != 3 || !info.Columns[0].PrimaryKey || info.Columns[1].Nullable {
		t.Fatalf("table info: %v %+v", err, info)
	}
	if len(info.Indexes) != 1 {
		t.Errorf("want the primary key index, got %+v", info.Indexes)
	}
	tables, err := m.ListTables(ctx, "shop")
	if err != nil || len(tables) != 2 {
		t.Fatalf("tables: %v %+v", err, tables)
	}

	// Guards.
	for _, name := range []string{"postgres", "keepme"} {
		var ie *InputError
		if err := m.DropDatabase(ctx, name); !asInput(err, &ie) {
			t.Errorf("dropping %s should be refused, got %v", name, err)
		}
	}
	var ie *InputError
	if err := m.DropRole(ctx, AdminRole); !asInput(err, &ie) {
		t.Errorf("dropping the admin role should be refused, got %v", err)
	}
	if _, err := m.CreateRole(ctx, "Bad-Name", ""); !asInput(err, &ie) {
		t.Errorf("invalid role name should be rejected, got %v", err)
	}
	if _, err := m.CreateTable(ctx, "shop", "public", "t", []ColumnDef{{Name: "a", Type: "text; drop table x"}}); !asInput(err, &ie) {
		t.Errorf("unlisted column type should be rejected, got %v", err)
	}

	// Cleanup path: reset password, drop table, database, role.
	if pw, err := m.ResetPassword(ctx, "shop", ""); err != nil || len(pw) < 20 {
		t.Errorf("reset password: %v %q", err, pw)
	}
	if err := m.DropTable(ctx, "shop", "public", "products"); err != nil {
		t.Errorf("drop table: %v", err)
	}
	if err := m.DropDatabase(ctx, "shop"); err != nil {
		t.Errorf("drop database: %v", err)
	}
	if err := m.DropRole(ctx, "shop"); err != nil {
		t.Errorf("drop role: %v", err)
	}
}

func asInput(err error, target **InputError) bool {
	ie, ok := err.(*InputError)
	if ok {
		*target = ie
	}
	return ok
}

func TestLiteralEscapes(t *testing.T) {
	if got := literal(`a'b\c`); got != `E'a''b\\c'` {
		t.Errorf("got %s", got)
	}
}

// TestBootstrapThroughSudo runs the whole bootstrap via a stand-in sudo, proving
// the password and the SQL/pg_hba payloads share stdin correctly and that a
// wrong password is reported as such.
func TestBootstrapThroughSudo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the sudo path is only used when not root")
	}
	_, env := cluster(t)

	dir := t.TempDir()
	script := "#!/bin/bash\nwhile [[ $1 == -* ]]; do case $1 in -u|-p) shift 2 ;; --) shift; break ;; *) shift ;; esac; done\n" +
		"IFS= read -r pw\nif [[ $pw != secret ]]; then echo 'Sorry, try again.' >&2; exit 1; fi\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	if _, err := Bootstrap(ctx, BootstrapOptions{Env: env, SudoPassword: "wrong"}); !errors.Is(err, privileged.ErrBadPassword) {
		t.Fatalf("wrong password: got %v, want ErrBadPassword", err)
	}
	url, err := Bootstrap(ctx, BootstrapOptions{Env: env, SudoPassword: "secret"})
	if err != nil {
		t.Fatalf("bootstrap via sudo: %v", err)
	}
	m, _ := New(url, nil, nil)
	if _, err := m.Status(ctx); err != nil {
		t.Fatalf("admin login after sudo bootstrap: %v", err)
	}
}
