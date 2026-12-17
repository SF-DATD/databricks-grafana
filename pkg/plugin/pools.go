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

// maxTokenPools is how many connection pools may stay open at once. Each pool holds its own Databricks sessions,
// so without a limit every distinct token (e.g. every pass-through user) would keep sessions open until idleTTL.
const maxTokenPools = 100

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
//
// A pool that a request is using is never closed: idle eviction, the maxPools limit, invalidate and Close skip
// it, and it is closed when its last request releases it.
type dbPools struct {
	mu           sync.Mutex
	token        tokenFunc
	newConnector connectorFactory
	settings     ConnectionSettings
	idleTTL      time.Duration
	maxPools     int
	now          func() time.Time
	pools        map[string]*pooledDB
	closed       bool
}

type pooledDB struct {
	db       *sql.DB
	lastUsed time.Time
	inUse    int
	// removed pools are no longer handed out and are closed once inUse drops to zero.
	removed bool
}

// newDBPools creates the pools. Pools unused for idleTTL are closed; an idleTTL of 0 keeps them forever.
func newDBPools(token tokenFunc, newConnector connectorFactory, settings ConnectionSettings, idleTTL time.Duration) *dbPools {
	return &dbPools{
		token:        token,
		newConnector: newConnector,
		settings:     settings,
		idleTTL:      idleTTL,
		maxPools:     maxTokenPools,
		now:          time.Now,
		pools:        map[string]*pooledDB{},
	}
}

// get returns the connection pool for the request's token, opening it on first use. The caller must call release
// once it no longer needs the pool to start queries; rows already returned keep their connection after release.
func (p *dbPools) get(ctx context.Context) (db *sql.DB, release func(), err error) {
	token, err := p.token(ctx)
	if err != nil {
		return nil, nil, err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, nil, errors.New("datasource is disposed")
	}
	now := p.now()
	toClose := p.removeIdleLocked(token, now)
	entry, ok := p.pools[token]
	if !ok {
		connector, err := p.newConnector(token)
		if err != nil {
			p.mu.Unlock()
			closeAll(toClose)
			return nil, nil, err
		}
		db := sql.OpenDB(connector)
		SetDatasourceSettings(db, p.settings)
		entry = &pooledDB{db: db}
		p.pools[token] = entry
	}
	entry.lastUsed = now
	entry.inUse++
	toClose = append(toClose, p.removeOverLimitLocked()...)
	p.mu.Unlock()

	closeAll(toClose)
	var once sync.Once
	return entry.db, func() { once.Do(func() { p.release(entry) }) }, nil
}

func (p *dbPools) release(entry *pooledDB) {
	p.mu.Lock()
	entry.inUse--
	entry.lastUsed = p.now()
	closeNow := entry.removed && entry.inUse == 0
	p.mu.Unlock()

	if closeNow {
		closeAll([]*sql.DB{entry.db})
	}
}

// invalidate closes the given pool so the next request opens a new one. It does nothing if the pool was already replaced.
func (p *dbPools) invalidate(stale *sql.DB) {
	p.mu.Lock()
	var toClose []*sql.DB
	for token, entry := range p.pools {
		if entry.db == stale {
			toClose = append(toClose, p.removeLocked(token)...)
		}
	}
	p.mu.Unlock()
	closeAll(toClose)
}

// Close closes every pool. Later calls to get fail.
func (p *dbPools) Close() error {
	p.mu.Lock()
	p.closed = true
	var toClose []*sql.DB
	for token := range p.pools {
		toClose = append(toClose, p.removeLocked(token)...)
	}
	p.mu.Unlock()
	closeAll(toClose)
	return nil
}

// removeIdleLocked removes pools unused for longer than idleTTL, except the one for the current token.
func (p *dbPools) removeIdleLocked(current string, now time.Time) []*sql.DB {
	if p.idleTTL <= 0 {
		return nil
	}
	var toClose []*sql.DB
	for token, entry := range p.pools {
		if token != current && entry.inUse == 0 && now.Sub(entry.lastUsed) > p.idleTTL {
			toClose = append(toClose, p.removeLocked(token)...)
		}
	}
	return toClose
}

// removeOverLimitLocked removes the least recently used pools while more than maxPools are open. Pools in use are
// skipped, so the limit can be exceeded while many tokens have requests running; requests never fail because of it.
func (p *dbPools) removeOverLimitLocked() []*sql.DB {
	var toClose []*sql.DB
	for len(p.pools) > p.maxPools {
		oldestToken, oldest := "", (*pooledDB)(nil)
		for token, entry := range p.pools {
			if entry.inUse == 0 && (oldest == nil || entry.lastUsed.Before(oldest.lastUsed)) {
				oldestToken, oldest = token, entry
			}
		}
		if oldest == nil {
			break
		}
		toClose = append(toClose, p.removeLocked(oldestToken)...)
	}
	return toClose
}

// removeLocked stops handing out a pool. It returns the pool if it can be closed now; otherwise the pool is closed
// when its last request releases it.
func (p *dbPools) removeLocked(token string) []*sql.DB {
	entry := p.pools[token]
	delete(p.pools, token)
	entry.removed = true
	if entry.inUse == 0 {
		return []*sql.DB{entry.db}
	}
	return nil
}

// closeAll closes pools outside the lock. Connections still in use (e.g. by unread rows) are closed when released.
func closeAll(dbs []*sql.DB) {
	for _, db := range dbs {
		if err := db.Close(); err != nil {
			log.DefaultLogger.Warn("Error closing DB connection", "err", err)
		}
	}
}
