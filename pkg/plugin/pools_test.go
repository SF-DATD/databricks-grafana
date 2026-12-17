package plugin

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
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

func mustGet(t *testing.T, p *dbPools, ctx context.Context) *sql.DB {
	t.Helper()
	db, err := p.get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	return db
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

	_, err := p.get(context.Background())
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
			db, err := p.get(withToken("A"))
			if err != nil {
				t.Errorf("get: %v", err)
			}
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

func TestDBPoolsEvictsIdle(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }

	a := mustGet(t, p, withToken("A"))
	now = now.Add(11 * time.Minute)
	b := mustGet(t, p, withToken("B"))

	if !isClosed(a) {
		t.Error("expected the idle pool for token A to be closed")
	}
	if isClosed(b) {
		t.Error("expected the pool for token B to stay open")
	}
	if again := mustGet(t, p, withToken("A")); again == a {
		t.Error("expected a new pool for token A after eviction")
	}
}

func TestDBPoolsKeepsRecentlyUsedPool(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)
	defer p.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }

	a := mustGet(t, p, withToken("A"))
	now = now.Add(9 * time.Minute)
	mustGet(t, p, withToken("A"))
	now = now.Add(9 * time.Minute)
	mustGet(t, p, withToken("B"))

	if isClosed(a) {
		t.Error("expected the pool for token A to stay open; it was used 9 minutes ago")
	}
}

func TestDBPoolsNoEvictionWhenTTLZero(t *testing.T) {
	factory := &recordingFactory{}
	p := newDBPools(noToken, factory.newConnector, ConnectionSettings{}, 0)
	defer p.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }

	first := mustGet(t, p, context.Background())
	now = now.Add(24 * time.Hour)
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
	if _, err := p.get(withToken("A")); err == nil {
		t.Error("expected get after Close to fail")
	}
}
