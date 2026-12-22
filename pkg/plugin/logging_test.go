package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/mullerpeter/databricks-grafana/pkg/integrations"
)

// recordingLogger serialises log arguments to JSON, like the SDK's hclog JSON logger does.
type recordingLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *recordingLogger) record(msg string, args ...interface{}) {
	encoded, err := json.Marshal(args)
	if err != nil {
		encoded = []byte(fmt.Sprintf("%+v", args))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, msg+" "+string(encoded))
}

func (l *recordingLogger) Debug(msg string, args ...interface{})  { l.record(msg, args...) }
func (l *recordingLogger) Info(msg string, args ...interface{})   { l.record(msg, args...) }
func (l *recordingLogger) Warn(msg string, args ...interface{})   { l.record(msg, args...) }
func (l *recordingLogger) Error(msg string, args ...interface{})  { l.record(msg, args...) }
func (l *recordingLogger) With(...interface{}) log.Logger         { return l }
func (l *recordingLogger) Level() log.Level                       { return log.Debug }
func (l *recordingLogger) FromContext(context.Context) log.Logger { return l }

func (l *recordingLogger) assertNotLogged(t *testing.T, secrets ...string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.lines {
		for _, secret := range secrets {
			if strings.Contains(line, secret) {
				t.Errorf("log line leaks %q: %s", secret, line)
			}
		}
	}
}

// lineStartingWith returns the first log line with the given message, failing the test if there is none.
func (l *recordingLogger) lineStartingWith(t *testing.T, msg string) string {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.lines {
		if strings.HasPrefix(line, msg+" ") {
			return line
		}
	}
	t.Fatalf("no %q log line in %q", msg, l.lines)
	return ""
}

func captureLogs(t *testing.T) *recordingLogger {
	t.Helper()
	original := log.DefaultLogger
	recorder := &recordingLogger{}
	log.DefaultLogger = recorder
	t.Cleanup(func() { log.DefaultLogger = original })
	return recorder
}

const (
	testAccessToken  = "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ1c2VyLWEifQ.c2lnbmF0dXJlLW9mLXVzZXItYQ"
	testIDToken      = "eyJ0eXAiOiJKV1QifQ.eyJlbWFpbCI6ImFAZXhhbXBsZS5jb20ifQ.aWQtdG9rZW4tc2ln"
	testCookie       = "grafana_session=0123456789abcdef0123456789abcdef"
	testClientSecret = "dose0123456789abcdef0123456789abcdef"
)

// newPassThroughTestDatasource returns a pass-through datasource whose connections answer every query.
func newPassThroughTestDatasource() *Datasource {
	factory := &recordingFactory{}
	return &Datasource{pools: newDBPools(integrations.PassThroughToken, factory.newConnector, ConnectionSettings{}, tokenPoolIdleTTL)}
}

func pluginContextWithSecret() backend.PluginContext {
	return backend.PluginContext{
		DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{
			UID:                     "databricks-uid",
			DecryptedSecureJSONData: map[string]string{"clientSecret": testClientSecret},
		},
	}
}

func setSensitiveHeaders(set func(key, value string)) {
	set(backend.OAuthIdentityTokenHeaderName, "Bearer "+testAccessToken)
	set(backend.OAuthIdentityIDTokenHeaderName, testIDToken)
	set(backend.CookiesHeaderName, testCookie)
	set("X-Dashboard-Uid", "dashboard-uid")
}

func assertRequestLoggedWithRedactedSecrets(t *testing.T, logs *recordingLogger, msg string) {
	t.Helper()
	logs.assertNotLogged(t, testAccessToken, testIDToken, testCookie, testClientSecret)

	line := logs.lineStartingWith(t, msg)
	for _, want := range []string{
		"Bearer eyJhbGci...[redacted, 70 chars]",
		"eyJ0eXAi...[redacted, 70 chars]",
		"grafana_...[redacted, 48 chars]",
		"dose0123...[redacted, 36 chars]",
		"dashboard-uid",
		"databricks-uid",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("%s log line should contain %q: %s", msg, want, line)
		}
	}
}

func TestQueryDataLogsRequestWithRedactedSecrets(t *testing.T) {
	logs := captureLogs(t)
	d := newPassThroughTestDatasource()
	defer d.Dispose()

	req := &backend.QueryDataRequest{
		PluginContext: pluginContextWithSecret(),
		Queries:       []backend.DataQuery{{RefID: "A", JSON: []byte(`{"rawSql":"SELECT 1"}`)}},
	}
	setSensitiveHeaders(req.SetHTTPHeader)
	if _, err := d.QueryData(context.Background(), req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertRequestLoggedWithRedactedSecrets(t, logs, "QueryData called")
	if got := req.PluginContext.DataSourceInstanceSettings.DecryptedSecureJSONData["clientSecret"]; got != testClientSecret {
		t.Fatalf("redaction must not modify the request, client secret is now %q", got)
	}
	if got := req.GetHTTPHeader(backend.OAuthIdentityTokenHeaderName); got != "Bearer "+testAccessToken {
		t.Fatalf("redaction must not modify the request, Authorization is now %q", got)
	}
}

func TestCheckHealthLogsRequestWithRedactedSecrets(t *testing.T) {
	logs := captureLogs(t)
	d := newPassThroughTestDatasource()
	defer d.Dispose()

	req := &backend.CheckHealthRequest{PluginContext: pluginContextWithSecret()}
	setSensitiveHeaders(req.SetHTTPHeader)
	if _, err := d.CheckHealth(context.Background(), req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertRequestLoggedWithRedactedSecrets(t, logs, "CheckHealth called")
}
