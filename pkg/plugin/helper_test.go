package plugin

import (
	"context"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/mullerpeter/databricks-grafana/pkg/integrations"
)

type recordingSender struct {
	responses []*backend.CallResourceResponse
}

func (s *recordingSender) Send(resp *backend.CallResourceResponse) error {
	s.responses = append(s.responses, resp)
	return nil
}

func autocompleteSQL(t *testing.T, path, body string) string {
	t.Helper()
	factory := &recordingFactory{}
	d := &Datasource{pools: newDBPools(integrations.PassThroughToken, factory.newConnector, ConnectionSettings{}, tokenPoolIdleTTL)}
	defer d.Dispose()

	req := &backend.CallResourceRequest{Path: path, Body: []byte(body)}
	req.SetHTTPHeader(backend.OAuthIdentityTokenHeaderName, "Bearer a")
	_ = d.CallResource(context.Background(), req, &recordingSender{})

	queries := factory.connectors[0].recordedQueries()
	if len(queries) != 1 {
		t.Fatalf("expected one query, got %v", queries)
	}
	return queries[0]
}

func TestAutocompleteQuotesIdentifiers(t *testing.T) {
	cases := []struct {
		path, body, want string
	}{
		{"schemas", `{"catalog":"my-catalog"}`, "SHOW SCHEMAS IN `my-catalog`"},
		{"schemas", "{\"catalog\":\"x` ; DROP TABLE t; --\"}", "SHOW SCHEMAS IN `x`` ; DROP TABLE t; --`"},
		{"tables", `{"schema":"sales"}`, "SHOW TABLES IN `sales`"},
		{"tables", `{"catalog":"main","schema":"sales"}`, "SHOW TABLES IN `main`.`sales`"},
		{"columns", `{"table":"main.sales.orders"}`, "DESCRIBE TABLE `main`.`sales`.`orders`"},
		{"columns", "{\"table\":\"orders`; DROP TABLE t\"}", "DESCRIBE TABLE `orders``; DROP TABLE t`"},
	}
	for _, c := range cases {
		if got := autocompleteSQL(t, c.path, c.body); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.path, c.body, got, c.want)
		}
	}
}
