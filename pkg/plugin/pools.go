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

// poolSweepInterval is how often idle pools are looked for. An idle pool is closed at most this long after its idleTTL.
var poolSweepInterval = time.Minute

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
// A pool that a request is using is never closed: the idle sweep, invalidate and Close skip it, and it is closed
// when its last request releases it. A pool that is no longer handed out (its session was invalidated, or it has
// been idle for idleTTL) is deprecated and closed as soon as nothing uses it.
type dbPools struct {
	mu           sync.Mutex
	token        tokenFunc
	newConnector connectorFactory
	settings     ConnectionSettings
	idleTTL      time.Duration
	now          func() time.Time
	pools        map[string]*pooledDB
	closed       bool
	stop         chan struct{}
}

type pooledDB struct {
	db       *sql.DB
	lastUsed time.Time
	inUse    int
	// removed pools are no longer handed out and are closed once inUse drops to zero.
	removed bool
}

// newDBPools creates the pools. Pools unused for idleTTL are closed by a background sweep; an idleTTL of 0 keeps
// them until invalidate or Close. Close must be called to stop the sweep.
func newDBPools(token tokenFunc, newConnector connectorFactory, settings ConnectionSettings, idleTTL time.Duration) *dbPools {
	p := &dbPools{
		token:        token,
		newConnector: newConnector,
		settings:     settings,
		idleTTL:      idleTTL,
		now:          time.Now,
		pools:        map[string]*pooledDB{},
		stop:         make(chan struct{}),
	}
	if idleTTL > 0 {
		go p.sweepLoop(poolSweepInterval)
	}
	return p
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
	entry, ok := p.pools[token]
	if !ok {
		connector, err := p.newConnector(token)
		if err != nil {
			p.mu.Unlock()
			return nil, nil, err
		}
		db := sql.OpenDB(connector)
		SetDatasourceSettings(db, p.settings)
		entry = &pooledDB{db: db}
		p.pools[token] = entry
	}
	entry.lastUsed = p.now()
	entry.inUse++
	p.mu.Unlock()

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

// Close closes every pool and stops the idle sweep. Later calls to get fail.
func (p *dbPools) Close() error {
	p.mu.Lock()
	if !p.closed {
		close(p.stop)
	}
	p.closed = true
	var toClose []*sql.DB
	for token := range p.pools {
		toClose = append(toClose, p.removeLocked(token)...)
	}
	p.mu.Unlock()
	closeAll(toClose)
	return nil
}

func (p *dbPools) sweepLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-ticker.C:
			p.sweep()
		}
	}
}

// sweep closes the pools that have been unused for longer than idleTTL. Pools in use are kept.
func (p *dbPools) sweep() {
	p.mu.Lock()
	toClose := p.removeIdleLocked()
	p.mu.Unlock()
	closeAll(toClose)
}

// removeIdleLocked removes pools unused for longer than idleTTL.
func (p *dbPools) removeIdleLocked() []*sql.DB {
	if p.idleTTL <= 0 {
		return nil
	}
	now := p.now()
	var toClose []*sql.DB
	for token, entry := range p.pools {
		if entry.inUse == 0 && now.Sub(entry.lastUsed) > p.idleTTL {
			toClose = append(toClose, p.removeLocked(token)...)
		}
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

// retire stops handing out the pool for token and closes it once no request uses it. A pool whose token was
// replaced by a rotation is retired at once, instead of waiting for the idle sweep to find it.
func (p *dbPools) retire(token string) {
	p.mu.Lock()
	var toClose []*sql.DB
	if _, ok := p.pools[token]; ok {
		toClose = p.removeLocked(token)
	}
	p.mu.Unlock()
	closeAll(toClose)
}

// closeAll closes pools outside the lock. Connections still in use (e.g. by unread rows) are closed when released.
func closeAll(dbs []*sql.DB) {
	for _, db := range dbs {
		if err := db.Close(); err != nil {
			log.DefaultLogger.Warn("Error closing DB connection", "err", err)
		}
	}
}
