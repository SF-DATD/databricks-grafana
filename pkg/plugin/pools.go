package plugin

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
)

// tokenFunc returns the access token a request must use. Requests with the same token share a connection pool.
type tokenFunc func(ctx context.Context) (string, error)

// connectorFactory builds a connector that authenticates with the given token.
type connectorFactory func(token string) (driver.Connector, error)

// noToken makes every request share a single connection pool.
func noToken(context.Context) (string, error) {
	return "", nil
}

// dbPools keeps one connection pool per access token. The Databricks kernel backend (used for Lakehouse//RT
// warehouses) only accepts static tokens, so a new token needs its own connector instead of a per-request header.
type dbPools struct {
	mu           sync.Mutex
	token        tokenFunc
	newConnector connectorFactory
	settings     ConnectionSettings
	idleTTL      time.Duration
	now          func() time.Time
	pools        map[string]*pooledDB
	closed       bool
}

type pooledDB struct {
	db       *sql.DB
	lastUsed time.Time
}

// newDBPools creates the pools. Pools unused for idleTTL are closed; an idleTTL of 0 keeps them forever.
func newDBPools(token tokenFunc, newConnector connectorFactory, settings ConnectionSettings, idleTTL time.Duration) *dbPools {
	return &dbPools{
		token:        token,
		newConnector: newConnector,
		settings:     settings,
		idleTTL:      idleTTL,
		now:          time.Now,
		pools:        map[string]*pooledDB{},
	}
}

// get returns the connection pool for the request's token, opening it on first use.
func (p *dbPools) get(ctx context.Context) (*sql.DB, error) {
	token, err := p.token(ctx)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errors.New("datasource is disposed")
	}
	now := p.now()
	idle := p.removeIdleLocked(token, now)
	entry, ok := p.pools[token]
	if !ok {
		connector, err := p.newConnector(token)
		if err != nil {
			p.mu.Unlock()
			closeAll(idle)
			return nil, err
		}
		db := sql.OpenDB(connector)
		SetDatasourceSettings(db, p.settings)
		entry = &pooledDB{db: db}
		p.pools[token] = entry
	}
	entry.lastUsed = now
	p.mu.Unlock()

	closeAll(idle)
	return entry.db, nil
}

// invalidate closes the given pool so the next request opens a new one. It does nothing if the pool was already replaced.
func (p *dbPools) invalidate(stale *sql.DB) {
	p.mu.Lock()
	var removed []*sql.DB
	for token, entry := range p.pools {
		if entry.db == stale {
			delete(p.pools, token)
			removed = append(removed, entry.db)
		}
	}
	p.mu.Unlock()
	closeAll(removed)
}

// Close closes every pool. Later calls to get fail.
func (p *dbPools) Close() error {
	p.mu.Lock()
	p.closed = true
	all := make([]*sql.DB, 0, len(p.pools))
	for _, entry := range p.pools {
		all = append(all, entry.db)
	}
	p.pools = map[string]*pooledDB{}
	p.mu.Unlock()
	closeAll(all)
	return nil
}

// removeIdleLocked removes pools unused for longer than idleTTL, except the one for the current token.
func (p *dbPools) removeIdleLocked(current string, now time.Time) []*sql.DB {
	if p.idleTTL <= 0 {
		return nil
	}
	var idle []*sql.DB
	for token, entry := range p.pools {
		if token != current && now.Sub(entry.lastUsed) > p.idleTTL {
			delete(p.pools, token)
			idle = append(idle, entry.db)
		}
	}
	return idle
}

// closeAll closes pools outside the lock; sql.DB.Close waits for running queries to finish.
func closeAll(dbs []*sql.DB) {
	for _, db := range dbs {
		if err := db.Close(); err != nil {
			log.DefaultLogger.Warn("Error closing DB connection", "err", err)
		}
	}
}
