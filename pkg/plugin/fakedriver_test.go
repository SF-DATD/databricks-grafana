package plugin

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"sync"
)

// fakeConnector records the token it was built for and the SQL it runs, and answers every query with queryErr,
// or with a single-row result when queryErr is nil.
type fakeConnector struct {
	token    string
	queryErr error

	mu      sync.Mutex
	queries []string
}

func (c *fakeConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeConn{connector: c, queryErr: c.queryErr}, nil
}

func (c *fakeConnector) record(query string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queries = append(c.queries, query)
}

func (c *fakeConnector) recordedQueries() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.queries...)
}

func (c *fakeConnector) Driver() driver.Driver { return fakeDriver{} }

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) { return nil, errors.New("not supported") }

type fakeConn struct {
	connector *fakeConnector
	queryErr  error
}

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (c *fakeConn) Close() error                        { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }

func (c *fakeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.connector.record(query)
	if c.queryErr != nil {
		return nil, c.queryErr
	}
	return &fakeRows{}, nil
}

func (c *fakeConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.connector.record(query)
	if c.queryErr != nil {
		return nil, c.queryErr
	}
	return driver.RowsAffected(0), nil
}

type fakeRows struct{ done bool }

func (r *fakeRows) Columns() []string { return []string{"1"} }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(1)
	return nil
}

// recordingFactory builds fakeConnectors and records the token of every call.
type recordingFactory struct {
	mu         sync.Mutex
	tokens     []string
	connectors []*fakeConnector
	queryErr   error
}

func (f *recordingFactory) newConnector(token string) (driver.Connector, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, token)
	connector := &fakeConnector{token: token, queryErr: f.queryErr}
	f.connectors = append(f.connectors, connector)
	return connector, nil
}

func (f *recordingFactory) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.tokens...)
}
