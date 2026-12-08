// Package pgadmin is the built-in PostgreSQL manager: databases, roles,
// tables, row browsing and a SQL runner, so nobody needs a separate client.
// It connects as a superuser role (see Bootstrap) and only ever interpolates
// identifiers that passed validation, quoted with pgx.Identifier.
package pgadmin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	AdminRole = "deployhelper_admin"
	AppsGroup = "dh_apps" // every provisioned app role joins this; pg_hba keys off it

	queryTimeout = 30 * time.Second
	maxResultRow = 1000
)

// InputError is a problem with what the user asked for; its message is safe
// to show as-is.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputf(format string, a ...any) error { return &InputError{fmt.Sprintf(format, a...)} }

var (
	nameRe  = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	identRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,62}$`)

	columnTypes = map[string]bool{
		"text": true, "integer": true, "bigint": true, "smallint": true, "serial": true,
		"bigserial": true, "boolean": true, "numeric": true, "real": true,
		"double precision": true, "date": true, "timestamp": true, "timestamptz": true,
		"uuid": true, "json": true, "jsonb": true, "bytea": true, "varchar(255)": true,
	}
)

type Manager struct {
	cfg            *pgx.ConnConfig
	protectedDBs   map[string]bool
	protectedRoles map[string]bool
}

// New prepares a manager for the given superuser connection URL. Names in
// protectedDBs/protectedRoles (for example the accounts database this agent
// itself uses) can't be dropped.
func New(adminURL string, protectedDBs, protectedRoles []string) (*Manager, error) {
	cfg, err := pgx.ParseConfig(adminURL)
	if err != nil {
		return nil, fmt.Errorf("invalid postgres url: %w", err)
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 5 * time.Second
	}
	m := &Manager{cfg: cfg, protectedDBs: map[string]bool{}, protectedRoles: map[string]bool{}}
	for _, d := range append([]string{"postgres", "template0", "template1"}, protectedDBs...) {
		m.protectedDBs[d] = true
	}
	for _, r := range append([]string{"postgres", AdminRole, AppsGroup, cfg.User}, protectedRoles...) {
		m.protectedRoles[r] = true
	}
	return m, nil
}

func (m *Manager) connect(ctx context.Context, database string) (*pgx.Conn, error) {
	cfg := m.cfg.Copy()
	if database != "" {
		cfg.Database = database
	}
	return pgx.ConnectConfig(ctx, cfg)
}

// exec runs one statement (no results wanted) on the given database.
func (m *Manager) exec(ctx context.Context, database, sql string) error {
	conn, err := m.connect(ctx, database)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, sql)
	return err
}

func validName(kind, s string) error {
	if !nameRe.MatchString(s) {
		return inputf("%s names must be lowercase letters, digits and underscores, starting with a letter or underscore (63 characters max)", kind)
	}
	return nil
}

func quoteIdent(kind, s string) (string, error) {
	if !identRe.MatchString(s) {
		return "", inputf("%q is not a valid %s name (letters, digits and underscores only)", s, kind)
	}
	return pgx.Identifier{s}.Sanitize(), nil
}

// literal quotes s as a string literal that is safe regardless of
// standard_conforming_strings.
func literal(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `''`)
	return `E'` + s + `'`
}

func randomPassword() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ---- status ----

type Status struct {
	Version string `json:"version"`
	Host    string `json:"host"`
	Port    string `json:"port"`
}

func (m *Manager) Status(ctx context.Context) (*Status, error) {
	conn, err := m.connect(ctx, "")
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	var v string
	if err := conn.QueryRow(ctx, `SHOW server_version`).Scan(&v); err != nil {
		return nil, err
	}
	return &Status{Version: v, Host: m.cfg.Host, Port: strconv.Itoa(int(m.cfg.Port))}, nil
}

// ---- databases ----

type Database struct {
	Name      string `json:"name"`
	Owner     string `json:"owner"`
	SizeBytes int64  `json:"sizeBytes"`
	Protected bool   `json:"protected"`
}

func (m *Manager) ListDatabases(ctx context.Context) ([]Database, error) {
	conn, err := m.connect(ctx, "")
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, `
		SELECT datname, pg_get_userbyid(datdba), pg_database_size(datname)
		FROM pg_database WHERE NOT datistemplate AND datallowconn ORDER BY datname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Database{}
	for rows.Next() {
		var d Database
		if err := rows.Scan(&d.Name, &d.Owner, &d.SizeBytes); err != nil {
			return nil, err
		}
		d.Protected = m.protectedDBs[d.Name]
		out = append(out, d)
	}
	return out, rows.Err()
}

func (m *Manager) CreateDatabase(ctx context.Context, name, owner string) error {
	if err := validName("database", name); err != nil {
		return err
	}
	sql := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if owner != "" {
		if err := validName("role", owner); err != nil {
			return err
		}
		sql += " OWNER " + pgx.Identifier{owner}.Sanitize()
	}
	return m.exec(ctx, "", sql)
}

func (m *Manager) DropDatabase(ctx context.Context, name string) error {
	if err := validName("database", name); err != nil {
		return err
	}
	if m.protectedDBs[name] {
		return inputf("%q is used by deployhelper or PostgreSQL itself and can't be dropped", name)
	}
	return m.exec(ctx, "", "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
}

// ---- roles ----

type Role struct {
	Name      string `json:"name"`
	CanLogin  bool   `json:"canLogin"`
	Superuser bool   `json:"superuser"`
	Databases int    `json:"databases"`
	Protected bool   `json:"protected"`
}

func (m *Manager) ListRoles(ctx context.Context) ([]Role, error) {
	conn, err := m.connect(ctx, "")
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, `
		SELECT r.rolname, r.rolcanlogin, r.rolsuper,
		       (SELECT count(*) FROM pg_database d WHERE d.datdba = r.oid)::int
		FROM pg_roles r WHERE r.rolname NOT LIKE 'pg\_%' ORDER BY r.rolname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Role{}
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.Name, &r.CanLogin, &r.Superuser, &r.Databases); err != nil {
			return nil, err
		}
		r.Protected = m.protectedRoles[r.Name]
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Manager) ensureAppsGroup(ctx context.Context) error {
	return m.exec(ctx, "", `DO $$ BEGIN
		IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '`+AppsGroup+`') THEN
			CREATE ROLE `+AppsGroup+` NOLOGIN;
		END IF; END $$`)
}

// CreateRole makes a login role. An empty password generates one; the
// password used is returned.
func (m *Manager) CreateRole(ctx context.Context, name, password string) (string, error) {
	if err := validName("role", name); err != nil {
		return "", err
	}
	if password == "" {
		var err error
		if password, err = randomPassword(); err != nil {
			return "", err
		}
	}
	if err := m.ensureAppsGroup(ctx); err != nil {
		return "", err
	}
	sql := "CREATE ROLE " + pgx.Identifier{name}.Sanitize() + " LOGIN PASSWORD " + literal(password) + " IN ROLE " + AppsGroup
	return password, m.exec(ctx, "", sql)
}

func (m *Manager) ResetPassword(ctx context.Context, name, password string) (string, error) {
	if err := validName("role", name); err != nil {
		return "", err
	}
	if password == "" {
		var err error
		if password, err = randomPassword(); err != nil {
			return "", err
		}
	}
	return password, m.exec(ctx, "", "ALTER ROLE "+pgx.Identifier{name}.Sanitize()+" WITH PASSWORD "+literal(password))
}

func (m *Manager) DropRole(ctx context.Context, name string) error {
	if err := validName("role", name); err != nil {
		return err
	}
	if m.protectedRoles[name] {
		return inputf("%q is used by deployhelper or PostgreSQL itself and can't be dropped", name)
	}
	return m.exec(ctx, "", "DROP ROLE "+pgx.Identifier{name}.Sanitize())
}

type Credentials struct {
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password"`
	Host     string `json:"host"`
	Port     string `json:"port"`
	URL      string `json:"url"`
}

// Provision creates a database together with a role of the same name that
// owns it, and returns the connection details.
func (m *Manager) Provision(ctx context.Context, name string) (*Credentials, error) {
	if err := validName("database", name); err != nil {
		return nil, err
	}
	password, err := m.CreateRole(ctx, name, "")
	if err != nil {
		return nil, err
	}
	if err := m.CreateDatabase(ctx, name, name); err != nil {
		_ = m.exec(ctx, "", "DROP ROLE "+pgx.Identifier{name}.Sanitize())
		return nil, err
	}
	// Owning the database isn't enough to create tables in it: the public schema is copied
	// from template1, and on many servers it belongs to postgres with CREATE taken away from
	// everyone else (servers hardened that way, or upgraded from an older PostgreSQL). Then
	// the app's first migration fails with "permission denied for schema public". Hand the
	// schema to the app's user too, so the database is fully its own.
	if err := m.exec(ctx, name, "ALTER SCHEMA public OWNER TO "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = m.exec(ctx, "", "DROP DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = m.exec(ctx, "", "DROP ROLE "+pgx.Identifier{name}.Sanitize())
		return nil, fmt.Errorf("could not give %s the public schema: %w", name, err)
	}
	port := strconv.Itoa(int(m.cfg.Port))
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(name, password),
		Host:   net.JoinHostPort(m.cfg.Host, port),
		Path:   "/" + name,
	}
	return &Credentials{Database: name, User: name, Password: password, Host: m.cfg.Host, Port: port, URL: u.String()}, nil
}

// ---- tables ----

type Table struct {
	Schema        string `json:"schema"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	EstimatedRows int64  `json:"estimatedRows"`
	SizeBytes     int64  `json:"sizeBytes"`
}

func (m *Manager) ListTables(ctx context.Context, database string) ([]Table, error) {
	if err := validName("database", database); err != nil {
		return nil, err
	}
	conn, err := m.connect(ctx, database)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, `
		SELECT n.nspname, c.relname, c.relkind::text, GREATEST(c.reltuples, 0)::bigint,
		       pg_total_relation_size(c.oid)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r','p','v','m')
		  AND n.nspname NOT IN ('pg_catalog','information_schema')
		  AND n.nspname NOT LIKE 'pg\_toast%' AND n.nspname NOT LIKE 'pg\_temp%'
		ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	kinds := map[string]string{"r": "table", "p": "table", "v": "view", "m": "materialized view"}
	out := []Table{}
	for rows.Next() {
		var t Table
		var kind string
		if err := rows.Scan(&t.Schema, &t.Name, &kind, &t.EstimatedRows, &t.SizeBytes); err != nil {
			return nil, err
		}
		t.Kind = kinds[kind]
		out = append(out, t)
	}
	return out, rows.Err()
}

type Column struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable"`
	Default    string `json:"default"`
	PrimaryKey bool   `json:"primaryKey"`
}

type Index struct {
	Name       string `json:"name"`
	Definition string `json:"definition"`
}

type TableInfo struct {
	Columns []Column `json:"columns"`
	Indexes []Index  `json:"indexes"`
}

func tableRef(schema, table string) (string, error) {
	if _, err := quoteIdent("schema", schema); err != nil {
		return "", err
	}
	if _, err := quoteIdent("table", table); err != nil {
		return "", err
	}
	return pgx.Identifier{schema, table}.Sanitize(), nil
}

func (m *Manager) TableInfo(ctx context.Context, database, schema, table string) (*TableInfo, error) {
	ref, err := tableRef(schema, table)
	if err != nil {
		return nil, err
	}
	if err := validName("database", database); err != nil {
		return nil, err
	}
	conn, err := m.connect(ctx, database)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)

	info := &TableInfo{Columns: []Column{}, Indexes: []Index{}}
	rows, err := conn.Query(ctx, `
		SELECT a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
		       COALESCE(pg_get_expr(d.adbin, d.adrelid), ''),
		       EXISTS (SELECT 1 FROM pg_index i WHERE i.indrelid = a.attrelid
		               AND i.indisprimary AND a.attnum = ANY (i.indkey))
		FROM pg_attribute a
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE a.attrelid = $1::regclass AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, ref)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c Column
		if err := rows.Scan(&c.Name, &c.Type, &c.Nullable, &c.Default, &c.PrimaryKey); err != nil {
			rows.Close()
			return nil, err
		}
		info.Columns = append(info.Columns, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	irows, err := conn.Query(ctx, `SELECT indexname, indexdef FROM pg_indexes
		WHERE schemaname = $1 AND tablename = $2 ORDER BY indexname`, schema, table)
	if err != nil {
		return nil, err
	}
	defer irows.Close()
	for irows.Next() {
		var ix Index
		if err := irows.Scan(&ix.Name, &ix.Definition); err != nil {
			return nil, err
		}
		info.Indexes = append(info.Indexes, ix)
	}
	return info, irows.Err()
}

type ColumnDef struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	NotNull    bool   `json:"notNull"`
	PrimaryKey bool   `json:"primaryKey"`
	Default    string `json:"default"`
}

// CreateTable builds and runs a CREATE TABLE statement, returning the SQL.
func (m *Manager) CreateTable(ctx context.Context, database, schema, name string, cols []ColumnDef) (string, error) {
	ref, err := tableRef(schema, name)
	if err != nil {
		return "", err
	}
	if err := validName("database", database); err != nil {
		return "", err
	}
	if len(cols) == 0 {
		return "", inputf("add at least one column")
	}

	var defs, pks []string
	seen := map[string]bool{}
	for _, c := range cols {
		q, err := quoteIdent("column", c.Name)
		if err != nil {
			return "", err
		}
		if seen[c.Name] {
			return "", inputf("column %q appears twice", c.Name)
		}
		seen[c.Name] = true
		if !columnTypes[c.Type] {
			return "", inputf("unsupported column type %q", c.Type)
		}
		def := q + " " + c.Type
		if c.NotNull || c.PrimaryKey {
			def += " NOT NULL"
		}
		if d := strings.TrimSpace(c.Default); d != "" {
			if strings.ContainsAny(d, ";") || strings.Contains(d, "--") {
				return "", inputf("default for %q can't contain ';' or '--'", c.Name)
			}
			def += " DEFAULT " + d
		}
		defs = append(defs, def)
		if c.PrimaryKey {
			pks = append(pks, q)
		}
	}
	if len(pks) > 0 {
		defs = append(defs, "PRIMARY KEY ("+strings.Join(pks, ", ")+")")
	}
	sql := "CREATE TABLE " + ref + " (\n  " + strings.Join(defs, ",\n  ") + "\n)"
	return sql, m.exec(ctx, database, sql)
}

func (m *Manager) DropTable(ctx context.Context, database, schema, table string) error {
	ref, err := tableRef(schema, table)
	if err != nil {
		return err
	}
	if err := validName("database", database); err != nil {
		return err
	}
	return m.exec(ctx, database, "DROP TABLE "+ref)
}

// ---- running SQL ----

type Result struct {
	Columns    []string    `json:"columns"`
	Rows       [][]*string `json:"rows"`
	RowCount   int64       `json:"rowCount"`
	Truncated  bool        `json:"truncated"`
	Command    string      `json:"command"`
	Error      string      `json:"error,omitempty"`
	DurationMs int64       `json:"durationMs"`
}

// Message turns a PostgreSQL or connection error into text fit to show a user.
func Message(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		msg := pe.Message
		if pe.Detail != "" {
			msg += " — " + pe.Detail
		}
		if pe.Hint != "" {
			msg += " (hint: " + pe.Hint + ")"
		}
		return msg
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "the statement took longer than " + queryTimeout.String() + " and was cancelled"
	}
	return err.Error()
}

// Query runs a script one statement at a time, like psql: each statement
// commits on its own unless the script opens a transaction with BEGIN. It
// returns a Result per statement and stops at the first failure, whose Result
// carries the error. At most maxRows rows per statement are kept.
func (m *Manager) Query(ctx context.Context, database, sql string, maxRows int) ([]Result, error) {
	if err := validName("database", database); err != nil {
		return nil, err
	}
	stmts := splitStatements(sql)
	if len(stmts) == 0 {
		return nil, inputf("enter a SQL statement")
	}
	if maxRows <= 0 || maxRows > maxResultRow {
		maxRows = maxResultRow
	}
	conn, err := m.connect(ctx, database)
	if err != nil {
		return nil, err
	}
	// Closing the connection also rolls back a transaction the script left open.
	defer conn.Close(context.Background())

	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	results := []Result{}
	for _, stmt := range stmts {
		res, failed := runStatement(ctx, conn, stmt, maxRows)
		results = append(results, res...)
		if failed {
			break
		}
	}
	return results, nil
}

// runStatement executes one statement and reports whether it failed.
func runStatement(ctx context.Context, conn *pgx.Conn, stmt string, maxRows int) ([]Result, bool) {
	results := []Result{}
	mrr := conn.PgConn().Exec(ctx, stmt)
	for mrr.NextResult() {
		rr := mrr.ResultReader()
		start := time.Now()
		res := Result{Columns: []string{}, Rows: [][]*string{}}
		for _, fd := range rr.FieldDescriptions() {
			res.Columns = append(res.Columns, fd.Name)
		}
		for rr.NextRow() {
			res.RowCount++
			if len(res.Rows) >= maxRows {
				res.Truncated = true
				continue
			}
			vals := rr.Values()
			row := make([]*string, len(vals))
			for i, v := range vals {
				if v != nil {
					s := string(v)
					row[i] = &s
				}
			}
			res.Rows = append(res.Rows, row)
		}
		tag, err := rr.Close()
		res.DurationMs = time.Since(start).Milliseconds()
		res.Command = tag.String()
		if len(res.Columns) == 0 {
			res.RowCount = tag.RowsAffected()
		}
		if err != nil {
			res.Error = Message(err)
			results = append(results, res)
			_ = mrr.Close()
			return results, true
		}
		results = append(results, res)
	}
	if err := mrr.Close(); err != nil {
		results = append(results, Result{Columns: []string{}, Rows: [][]*string{}, Error: Message(err)})
		return results, true
	}
	return results, false
}

type RowsOptions struct {
	Limit  int
	Offset int
	Sort   string
	Desc   bool
}

type RowsResult struct {
	Result
	Total int64 `json:"total"` // -1 when counting timed out
}

func (m *Manager) Rows(ctx context.Context, database, schema, table string, opt RowsOptions) (*RowsResult, error) {
	ref, err := tableRef(schema, table)
	if err != nil {
		return nil, err
	}
	if opt.Limit <= 0 || opt.Limit > 500 {
		opt.Limit = 50
	}
	if opt.Offset < 0 {
		opt.Offset = 0
	}
	sql := "SELECT * FROM " + ref
	if opt.Sort != "" {
		q, err := quoteIdent("column", opt.Sort)
		if err != nil {
			return nil, err
		}
		dir := "ASC"
		if opt.Desc {
			dir = "DESC"
		}
		sql += " ORDER BY " + q + " " + dir
	}
	sql += fmt.Sprintf(" LIMIT %d OFFSET %d", opt.Limit, opt.Offset)

	results, err := m.Query(ctx, database, sql, opt.Limit)
	if err != nil {
		return nil, err
	}
	out := &RowsResult{Total: -1}
	if len(results) > 0 {
		out.Result = results[0]
	}
	if out.Error != "" {
		return out, nil
	}
	countCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if c, err := m.Query(countCtx, database, "SELECT count(*) FROM "+ref, 1); err == nil &&
		len(c) == 1 && c[0].Error == "" && len(c[0].Rows) == 1 && c[0].Rows[0][0] != nil {
		if n, err := strconv.ParseInt(*c[0].Rows[0][0], 10, 64); err == nil {
			out.Total = n
		}
	}
	return out, nil
}
