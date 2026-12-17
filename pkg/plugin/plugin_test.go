package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func newTestDatasource(t *testing.T, jsonData string, secrets map[string]string) (*Datasource, error) {
	t.Helper()
	instance, err := NewSampleDatasource(context.Background(), backend.DataSourceInstanceSettings{
		JSONData:                []byte(jsonData),
		DecryptedSecureJSONData: secrets,
	})
	if err != nil {
		return nil, err
	}
	ds := instance.(*Datasource)
	t.Cleanup(ds.Dispose)
	return ds, nil
}

func TestPassThroughDatasourceUsesPoolPerUser(t *testing.T) {
	ds, err := newTestDatasource(t, `{"hostname":"example.cloud.databricks.com","path":"/sql/1.0/warehouses/abc","authenticationMethod":"oauth2_pass_through"}`, nil)
	if err != nil {
		t.Fatalf("NewSampleDatasource: %v", err)
	}

	a1, err := ds.pools.get(AddPassTroughTokenToContext(context.Background(), "Bearer token-a"))
	if err != nil {
		t.Fatalf("get A: %v", err)
	}
	a2, err := ds.pools.get(AddPassTroughTokenToContext(context.Background(), "Bearer token-a"))
	if err != nil {
		t.Fatalf("get A again: %v", err)
	}
	b, err := ds.pools.get(AddPassTroughTokenToContext(context.Background(), "Bearer token-b"))
	if err != nil {
		t.Fatalf("get B: %v", err)
	}

	if a1 != a2 {
		t.Error("expected the same pool for the same user token")
	}
	if a1 == b {
		t.Error("expected different pools for different user tokens")
	}
	if _, err := ds.pools.get(context.Background()); err == nil {
		t.Error("expected an error when no pass-through token is present")
	}
}

func TestClientCredentialsDatasourceDefersTokenFetch(t *testing.T) {
	_, err := newTestDatasource(t, `{"hostname":"example.cloud.databricks.com","path":"/sql/1.0/warehouses/abc","authenticationMethod":"oauth2_client_credentials","clientId":"id","externalCredentialsUrl":"http://127.0.0.1:1/token"}`, map[string]string{"clientSecret": "secret"})
	if err != nil {
		t.Fatalf("NewSampleDatasource must not contact the token endpoint: %v", err)
	}
}

func TestNewSampleDatasourceValidation(t *testing.T) {
	tests := []struct {
		name     string
		jsonData string
		secrets  map[string]string
		wantErr  string
	}{
		{
			name:     "missing hostname",
			jsonData: `{"path":"/sql","authenticationMethod":"m2m"}`,
			wantErr:  "connection settings missing required field hostname",
		},
		{
			name:     "missing path",
			jsonData: `{"hostname":"h","authenticationMethod":"m2m"}`,
			wantErr:  "connection settings missing required field path",
		},
		{
			name:     "m2m without client id",
			jsonData: `{"hostname":"h","path":"/sql","authenticationMethod":"m2m"}`,
			secrets:  map[string]string{"clientSecret": "s"},
			wantErr:  "connection settings missing required field client id",
		},
		{
			name:     "m2m without client secret",
			jsonData: `{"hostname":"h","path":"/sql","authenticationMethod":"m2m","clientId":"id"}`,
			wantErr:  "connection settings missing required field client secret",
		},
		{
			name:     "client credentials without credentials url",
			jsonData: `{"hostname":"h","path":"/sql","authenticationMethod":"oauth2_client_credentials","clientId":"id"}`,
			secrets:  map[string]string{"clientSecret": "s"},
			wantErr:  "connection settings missing required field oauth credentials url",
		},
		{
			name:     "unknown authentication method",
			jsonData: `{"hostname":"h","path":"/sql","authenticationMethod":"basic"}`,
			wantErr:  "invalid authentication method: basic",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newTestDatasource(t, tt.jsonData, tt.secrets)
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("NewSampleDatasource error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestQueryContextRetriesInvalidSessionOnce(t *testing.T) {
	factory := &recordingFactory{queryErr: errors.New("Invalid SessionHandle: 01ef")}
	ds := &Datasource{pools: newDBPools(noToken, factory.newConnector, ConnectionSettings{}, 0)}
	defer ds.Dispose()

	_, err := ds.QueryContext(context.Background(), "SELECT 1")

	if err == nil || !strings.Contains(err.Error(), "Invalid SessionHandle") {
		t.Fatalf("QueryContext error = %v, want the invalid session error", err)
	}
	if got := len(factory.calls()); got != 2 {
		t.Errorf("opened %d pools, want 2 (original and one retry)", got)
	}
}

func TestExecContextRetriesInvalidSessionOnce(t *testing.T) {
	factory := &recordingFactory{queryErr: errors.New("Invalid SessionHandle: 01ef")}
	ds := &Datasource{pools: newDBPools(noToken, factory.newConnector, ConnectionSettings{}, 0)}
	defer ds.Dispose()

	err := ds.ExecContext(context.Background(), "SET x = 1")

	if err == nil || !strings.Contains(err.Error(), "Invalid SessionHandle") {
		t.Fatalf("ExecContext error = %v, want the invalid session error", err)
	}
	if got := len(factory.calls()); got != 2 {
		t.Errorf("opened %d pools, want 2 (original and one retry)", got)
	}
}

func TestQueryContextUsesRequestToken(t *testing.T) {
	factory := &recordingFactory{}
	ds := &Datasource{pools: newDBPools(tokenFromTestContext, factory.newConnector, ConnectionSettings{}, 10*time.Minute)}
	defer ds.Dispose()

	rows, err := ds.QueryContext(withToken("user-token"), "SELECT 1")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	rows.Close()

	if got := factory.calls(); len(got) != 1 || got[0] != "user-token" {
		t.Errorf("connector tokens = %v, want [user-token]", got)
	}
}
