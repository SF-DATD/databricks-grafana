package plugin

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"sync"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

type statementRecorder struct {
	mu         sync.Mutex
	statements []string
}

func (r *statementRecorder) record(statement string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statements = append(r.statements, statement)
}

func (r *statementRecorder) Connect(context.Context) (driver.Conn, error) {
	return &recordingConn{recorder: r}, nil
}

func (r *statementRecorder) Driver() driver.Driver {
	return nil
}

type recordingConn struct {
	recorder *statementRecorder
}

func (c *recordingConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepared statements are not supported")
}

func (c *recordingConn) Close() error {
	return nil
}

func (c *recordingConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transactions are not supported")
}

func (c *recordingConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.recorder.record(query)
	return driver.RowsAffected(0), nil
}

func (c *recordingConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.recorder.record(query)
	return emptyRows{}, nil
}

type emptyRows struct{}

func (emptyRows) Columns() []string {
	return []string{"value"}
}

func (emptyRows) Close() error {
	return nil
}

func (emptyRows) Next([]driver.Value) error {
	return io.EOF
}

// runQuery runs rawSQL through the same path as a dashboard query and returns the statements sent to the database.
func runQuery(t *testing.T, rawSQL string) []string {
	t.Helper()
	recorder := &statementRecorder{}
	pools := newDBPools(noToken, func(string) (driver.Connector, error) { return recorder, nil }, ConnectionSettings{}, 0)
	defer pools.Close()

	rawJSON, err := json.Marshal(map[string]string{"rawSql": rawSQL})
	if err != nil {
		t.Fatal(err)
	}
	d := &Datasource{pools: pools}
	response := d.query(context.Background(), backend.PluginContext{}, backend.DataQuery{JSON: rawJSON})
	if response.Error != nil {
		t.Fatalf("query failed: %v", response.Error)
	}

	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return recorder.statements
}

func TestSplitSQLStatements(t *testing.T) {
	cases := []struct {
		name, query string
		want        []string
	}{
		{"no semicolon", "SELECT 1", []string{"SELECT 1"}},
		{"two statements", "SELECT 1; SELECT 2", []string{"SELECT 1", " SELECT 2"}},
		{"trailing semicolon", "SELECT 1;", []string{"SELECT 1", ""}},
		{"single-quoted literal", "SELECT 'a;b'", []string{"SELECT 'a;b'"}},
		{"double-quoted literal", `SELECT "a;b"`, []string{`SELECT "a;b"`}},
		{"backtick identifier", "SELECT `a;b` FROM t", []string{"SELECT `a;b` FROM t"}},
		{"backslash escaped quote", `SELECT 'it\'s; here'; SELECT 2`, []string{`SELECT 'it\'s; here'`, " SELECT 2"}},
		{"escaped backslash before closing quote", `SELECT 'a\\'; SELECT 2`, []string{`SELECT 'a\\'`, " SELECT 2"}},
		{"doubled quote inside literal", "SELECT 'it''s; here'", []string{"SELECT 'it''s; here'"}},
		{"doubled backtick inside identifier", "SELECT `a``;b`", []string{"SELECT `a``;b`"}},
		{"backslash is not an escape in identifiers", "SELECT `a\\`; SELECT 2", []string{"SELECT `a\\`", " SELECT 2"}},
		{"line comment", "SELECT 1 -- a; b\n; SELECT 2", []string{"SELECT 1 -- a; b\n", " SELECT 2"}},
		{"block comment", "SELECT /* a; b */ 1; SELECT 2", []string{"SELECT /* a; b */ 1", " SELECT 2"}},
		{"unterminated literal keeps the rest", "SELECT 'a; SELECT 2", []string{"SELECT 'a; SELECT 2"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitSQLStatements(tc.query)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("splitSQLStatements(%q)\n got: %q\nwant: %q", tc.query, got, tc.want)
			}
		})
	}
}

func TestIsBlankStatement(t *testing.T) {
	cases := []struct {
		statement string
		want      bool
	}{
		{"", true},
		{" \n\t", true},
		{"-- note", true},
		{"/* note */ \n-- more", true},
		{"/* unterminated", true},
		{"SELECT 1", false},
		{"/* note */ SELECT 1", false},
		{"' '", false},
		{"`x`", false},
	}

	for _, tc := range cases {
		t.Run(tc.statement, func(t *testing.T) {
			if got := isBlankStatement(tc.statement); got != tc.want {
				t.Fatalf("isBlankStatement(%q) = %v, want %v", tc.statement, got, tc.want)
			}
		})
	}
}

func TestQuerySendsSemicolonsInsideLiteralsUnchanged(t *testing.T) {
	cases := []struct {
		name, rawSQL string
		want         []string
	}{
		{
			name:   "single-quoted literal",
			rawSQL: "SELECT 'a;b' AS v",
			want:   []string{"SELECT 'a;b' AS v"},
		},
		{
			name:   "backslash-escaped quote before a semicolon",
			rawSQL: `SELECT 'it\'s; here' AS v`,
			want:   []string{`SELECT 'it\'s; here' AS v`},
		},
		{
			name:   "double-quoted literal",
			rawSQL: `SELECT "a;b" AS v`,
			want:   []string{`SELECT "a;b" AS v`},
		},
		{
			name:   "quoted identifier",
			rawSQL: "SELECT 1 AS `a;b`",
			want:   []string{"SELECT 1 AS `a;b`"},
		},
		{
			name:   "semicolon in a comment",
			rawSQL: "SELECT 1 AS v -- note; more",
			want:   []string{"SELECT 1 AS v -- note; more"},
		},
		{
			name:   "literal followed by a real statement separator",
			rawSQL: "SELECT 'a;b' AS v; SELECT 2 AS w",
			want:   []string{"SELECT 'a;b' AS v", " SELECT 2 AS w"},
		},
		{
			name:   "trailing comment after the last statement is not sent",
			rawSQL: "SELECT 1; -- note",
			want:   []string{"SELECT 1; -- note"},
		},
		{
			name:   "trailing comment after a separator is not sent",
			rawSQL: "SELECT 1; SELECT 2; -- done",
			want:   []string{"SELECT 1", " SELECT 2"},
		},
		{
			name:   "empty statement between separators is not sent",
			rawSQL: "SELECT 1;; SELECT 2",
			want:   []string{"SELECT 1", " SELECT 2"},
		},
		{
			name:   "comment-only statement between separators is not sent",
			rawSQL: "SELECT 1; /* note */ ; SELECT 2",
			want:   []string{"SELECT 1", " SELECT 2"},
		},
		{
			name:   "statement with only a string literal is kept",
			rawSQL: "SELECT 1; ' '",
			want:   []string{"SELECT 1", " ' '"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runQuery(t, tc.rawSQL)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("statements sent to Databricks\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}
