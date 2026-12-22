package plugin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

type tokenKey struct{}

func withToken(token string) context.Context {
	return context.WithValue(context.Background(), tokenKey{}, token)
}

func tokenFromTestContext(ctx context.Context) (string, error) {
	token, _ := ctx.Value(tokenKey{}).(string)
	if token == "" {
		return "", errors.New("token is missing")
	}
	return token, nil
}

// setNow replaces the pool clock. It takes the lock because the sweep goroutine reads the clock.
func setNow(p *dbPools, now func() time.Time) {
	p.mu.Lock()
	p.now = now
	p.mu.Unlock()
}

// mustGet returns the request's pool and releases it immediately, like a request that has finished.
func mustGet(t *testing.T, p *dbPools, ctx context.Context) *sql.DB {
	t.Helper()
	db, release := mustAcquire(t, p, ctx)
	release()
	return db
}

// mustAcquire returns the request's pool without releasing it, like a request that is still running.
func mustAcquire(t *testing.T, p *dbPools, ctx context.Context) (*sql.DB, func()) {
	t.Helper()
	db, release, err := p.get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	return db, release
}

func isClosed(db *sql.DB) bool {
	return db.Ping() != nil
}

func TestDBPoolsReusesPoolPerToken(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()

	a1 := mustGet(t, p, withToken("A"))
	a2 := mustGet(t, p, withToken("A"))
	b := mustGet(t, p, withToken("B"))

	if a1 != a2 {
		t.Error("expected the same pool for repeated token A")
	}
	if a1 == b {
		t.Error("expected different pools for tokens A and B")
	}
	if got, want := factory.calls(), []string{"A", "B"}; !reflect.DeepEqual(got, want) {
		t.Errorf("connector factory calls = %v, want %v", got, want)
	}
}

func TestDBPoolsNoTokenSharesOnePool(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(noToken, factory.newConnector, ConnectionSettings{}, 0)
	defer p.Close()

	first := mustGet(t, p, context.Background())
	second := mustGet(t, p, withToken("ignored"))

	if first != second {
		t.Error("expected a single shared pool")
	}
	if got := len(factory.calls()); got != 1 {
		t.Errorf("connector factory called %d times, want 1", got)
	}
}

func TestDBPoolsTokenError(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()

	_, _, err := p.get(context.Background())
	if err == nil || err.Error() != "token is missing" {
		t.Fatalf("get error = %v, want %q", err, "token is missing")
	}
	if got := len(factory.calls()); got != 0 {
		t.Errorf("connector factory called %d times, want 0", got)
	}
}

func TestDBPoolsConcurrentSameToken(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()

	var wg sync.WaitGroup
	dbs := make([]*sql.DB, 50)
	for i := range dbs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			db, release, err := p.get(withToken("A"))
			if err != nil {
				t.Errorf("get: %v", err)
				return
			}
			release()
			dbs[i] = db
		}(i)
	}
	wg.Wait()

	for _, db := range dbs[1:] {
		if db != dbs[0] {
			t.Fatal("expected every goroutine to get the same pool")
		}
	}
	if got := len(factory.calls()); got != 1 {
		t.Errorf("connector factory called %d times, want 1", got)
	}
}

func TestDBPoolsSweepClosesIdle(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setNow(p, func() time.Time { return now })

	a := mustGet(t, p, withToken("A"))
	now = now.Add(11 * time.Minute)
	b := mustGet(t, p, withToken("B"))
	p.sweep()

	if !isClosed(a) {
		t.Error("expected the idle pool for token A to be closed")
	}
	if isClosed(b) {
		t.Error("expected the pool for token B to stay open")
	}
	if again := mustGet(t, p, withToken("A")); again == a {
		t.Error("expected a new pool for token A after the sweep")
	}
}

func TestDBPoolsSweepKeepsRecentlyUsedPool(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setNow(p, func() time.Time { return now })

	a := mustGet(t, p, withToken("A"))
	now = now.Add(9 * time.Minute)
	mustGet(t, p, withToken("A"))
	now = now.Add(9 * time.Minute)
	p.sweep()

	if isClosed(a) {
		t.Error("expected the pool for token A to stay open; it was used 9 minutes ago")
	}
}

func TestDBPoolsNoSweepWhenTTLZero(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(noToken, factory.newConnector, ConnectionSettings{}, 0)
	defer p.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setNow(p, func() time.Time { return now })

	first := mustGet(t, p, context.Background())
	now = now.Add(24 * time.Hour)
	p.sweep()
	second := mustGet(t, p, context.Background())

	if first != second || isClosed(first) {
		t.Error("expected the shared pool to survive without an idle TTL")
	}
}

func TestDBPoolsInvalidate(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()

	stale := mustGet(t, p, withToken("A"))
	p.invalidate(stale)
	fresh := mustGet(t, p, withToken("A"))

	if fresh == stale {
		t.Fatal("expected a new pool after invalidate")
	}
	if !isClosed(stale) {
		t.Error("expected the invalidated pool to be closed")
	}

	p.invalidate(stale)
	if current := mustGet(t, p, withToken("A")); current != fresh || isClosed(fresh) {
		t.Error("invalidating an already replaced pool must not touch the current one")
	}
}

func TestDBPoolsClose(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)

	a := mustGet(t, p, withToken("A"))
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if !isClosed(a) {
		t.Error("expected Close to close every pool")
	}
	if _, _, err := p.get(withToken("A")); err == nil {
		t.Error("expected get after Close to fail")
	}
}

func TestDBPoolsSweepKeepsIdlePoolInUse(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setNow(p, func() time.Time { return now })

	a, releaseA := mustAcquire(t, p, withToken("A"))
	now = now.Add(11 * time.Minute)
	p.sweep()

	if isClosed(a) {
		t.Fatal("a pool in use must not be closed for being idle")
	}
	if again := mustGet(t, p, withToken("A")); again != a {
		t.Fatal("a pool in use must keep being handed out to its token")
	}
	releaseA()
	now = now.Add(11 * time.Minute)
	p.sweep()
	if !isClosed(a) {
		t.Error("expected the pool for token A to be closed once released and idle")
	}
}

func TestDBPoolsDoesNotCapOpenPools(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setNow(p, func() time.Time { return now })

	const tokens = 300
	dbs := make([]*sql.DB, tokens)
	releases := make([]func(), tokens)
	for i := range dbs {
		dbs[i], releases[i] = mustAcquire(t, p, withToken(fmt.Sprintf("token-%d", i)))
	}
	for i, db := range dbs {
		if isClosed(db) {
			t.Fatalf("pool %d was closed while its request was running", i)
		}
	}
	if got := len(p.pools); got != tokens {
		t.Fatalf("%d pools open, want %d: open pools are not capped", got, tokens)
	}

	for _, release := range releases {
		release()
	}
	now = now.Add(11 * time.Minute)
	p.sweep()

	for i, db := range dbs {
		if !isClosed(db) {
			t.Fatalf("pool %d stayed open after it went idle", i)
		}
	}
	if got := len(p.pools); got != 0 {
		t.Errorf("%d pools open after the sweep, want 0", got)
	}
}

func TestDBPoolsInvalidateWaitsForRequests(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()

	stale, releaseOther := mustAcquire(t, p, withToken("A"))
	p.invalidate(stale)

	if isClosed(stale) {
		t.Fatal("an invalidated pool must stay open while another request uses it")
	}
	if fresh := mustGet(t, p, withToken("A")); fresh == stale {
		t.Error("expected a new pool after invalidate")
	}
	releaseOther()
	if !isClosed(stale) {
		t.Error("expected the invalidated pool to be closed when its last request released it")
	}
}

func TestDBPoolsCloseWaitsForRequests(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)

	a, release := mustAcquire(t, p, withToken("A"))
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if isClosed(a) {
		t.Fatal("Close must not close a pool a request is still using")
	}
	release()
	release()
	if !isClosed(a) {
		t.Error("expected the pool to be closed when its last request released it")
	}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestDBPoolsSweepLoopClosesIdlePools(t *testing.T) {
	previous := poolSweepInterval
	poolSweepInterval = 5 * time.Millisecond
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	poolSweepInterval = previous
	defer p.Close()
	clock := &fakeClock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	setNow(p, clock.Now)

	a := mustGet(t, p, withToken("A"))
	clock.Add(11 * time.Minute)

	deadline := time.Now().Add(5 * time.Second)
	for !isClosed(a) {
		if time.Now().After(deadline) {
			t.Fatal("the sweep loop did not close the idle pool")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDBPoolsRetireClosesIdlePool(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()

	a := mustGet(t, p, withToken("A"))
	p.retire("A")

	if !isClosed(a) {
		t.Error("expected retire to close the idle pool for token A")
	}
	if again := mustGet(t, p, withToken("A")); again == a {
		t.Error("expected a new pool for token A after retire")
	}
}

func TestDBPoolsRetireWaitsForRequests(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()

	a, release := mustAcquire(t, p, withToken("A"))
	p.retire("A")

	if isClosed(a) {
		t.Fatal("retire must not close a pool a request is still using")
	}
	release()
	if !isClosed(a) {
		t.Error("expected the retired pool to be closed when its last request released it")
	}
}

type sequenceTokenSource struct {
	tokens []string
	calls  int
}

func (s *sequenceTokenSource) Token() (*oauth2.Token, error) {
	token := s.tokens[min(s.calls, len(s.tokens)-1)]
	s.calls++
	return &oauth2.Token{AccessToken: token}, nil
}

func TestClientCredentialsRotationRetiresSupersededPool(t *testing.T) {
	source := &sequenceTokenSource{tokens: []string{"T1", "T1", "T2"}}
	factory := &recordingFactory{}
	var pools *dbPools
	pools = newDBPools(tokenFromSource(source, func(previous string) { pools.retire(previous) }), factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer pools.Close()

	first := mustGet(t, pools, context.Background())
	if again := mustGet(t, pools, context.Background()); again != first {
		t.Fatal("expected the same pool while the token is unchanged")
	}
	rotated := mustGet(t, pools, context.Background())

	if rotated == first {
		t.Fatal("expected a new pool after the token rotated")
	}
	if !isClosed(first) {
		t.Error("expected the pool of the replaced token to be closed on rotation, without waiting for the idle sweep")
	}
	if isClosed(rotated) {
		t.Error("expected the pool of the new token to stay open")
	}
}
