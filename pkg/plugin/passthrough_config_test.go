package plugin

import (
	"context"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func TestValidatePassThroughHostname(t *testing.T) {
	allowed := []string{
		"adb-1234567890123456.7.azuredatabricks.net",
		"https://adb-1234567890123456.7.azuredatabricks.net",
		"dbc-a1b2c3d4-e5f6.cloud.databricks.com",
		"1234567890123456.7.gcp.databricks.com",
		"ADB-1.2.AzureDatabricks.NET",
		"adb-1.2.databricks.azure.cn",
		"adb-1.2.azuredatabricks.us",
		"dbc-1.cloud.databricks.us",
		"dbc-1.cloud.databricks.mil",
	}
	for _, hostname := range allowed {
		if err := validatePassThroughHostname(hostname, nil); err != nil {
			t.Errorf("%q should be allowed, got %v", hostname, err)
		}
	}

	rejected := []string{
		"",
		"http://adb-1.2.azuredatabricks.net",
		"attacker.example.com",
		"azuredatabricks.net.attacker.example.com",
		"attacker.example.com/.azuredatabricks.net",
		"attacker.example.com#.azuredatabricks.net",
		"attacker.example.com?.azuredatabricks.net",
		"user@attacker.example.com",
		"attacker.example.com:443.azuredatabricks.net",
		"adb-1.2.azuredatabricks.net:8443",
		"https://adb-1.2.azuredatabricks.net/path",
		"notazuredatabricks.net",
		".azuredatabricks.net",
		"localhost",
	}
	for _, hostname := range rejected {
		if err := validatePassThroughHostname(hostname, nil); err == nil {
			t.Errorf("%q should be rejected", hostname)
		}
	}
}

func TestValidatePassThroughHostnameAllowsAdminConfiguredHosts(t *testing.T) {
	extra := []string{"data.example.com", "*.corp.example.com"}

	for _, hostname := range []string{
		"data.example.com",
		"https://data.example.com",
		"DATA.Example.com",
		"ws1.corp.example.com",
		"a.b.corp.example.com",
		"adb-1.2.azuredatabricks.net",
	} {
		if err := validatePassThroughHostname(hostname, extra); err != nil {
			t.Errorf("%q should be allowed, got %v", hostname, err)
		}
	}

	for _, hostname := range []string{
		"corp.example.com",
		"xcorp.example.com",
		"evil-data.example.com",
		"data.example.com.attacker.example",
		"http://data.example.com",
		"data.example.com:8443",
		"attacker.example.com/.corp.example.com",
	} {
		if err := validatePassThroughHostname(hostname, extra); err == nil {
			t.Errorf("%q should be rejected", hostname)
		}
	}
}

func TestParseAllowedHosts(t *testing.T) {
	got := parseAllowedHosts(" data.example.com , *.Corp.Example.com,, https://scheme.example.com, *, *.com, bad/path.example.com, example ")
	want := []string{"data.example.com", "*.corp.example.com"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("parseAllowedHosts = %q, want %q", got, want)
	}
}

func TestNewDatasourceAcceptsAdminConfiguredHostForPassThrough(t *testing.T) {
	if _, err := NewSampleDatasource(context.Background(), passThroughSettings("data.example.com")); err == nil {
		t.Fatal("a custom domain must be rejected unless a Grafana admin allows it")
	}

	t.Setenv(passThroughAllowedHostsEnv, "data.example.com")
	instance, err := NewSampleDatasource(context.Background(), passThroughSettings("data.example.com"))
	if err != nil {
		t.Fatalf("admin-allowed host should be accepted: %v", err)
	}
	instance.(*Datasource).Dispose()
}

func passThroughSettings(hostname string) backend.DataSourceInstanceSettings {
	return backend.DataSourceInstanceSettings{
		JSONData: []byte(`{"hostname":"` + hostname + `","path":"/sql/1.0/warehouses/abc","authenticationMethod":"oauth2_pass_through"}`),
	}
}

func TestNewDatasourceRejectsUntrustedHostForPassThrough(t *testing.T) {
	if _, err := NewSampleDatasource(context.Background(), passThroughSettings("http://attacker.example.com")); err == nil {
		t.Fatal("expected an error for an untrusted pass-through host")
	}
}

func TestNewDatasourceChecksHostForBothPassThroughMethods(t *testing.T) {
	for _, method := range []string{"oauth2_pass_through", "azure_entra_pass_thru"} {
		settings := func(hostname string) backend.DataSourceInstanceSettings {
			return backend.DataSourceInstanceSettings{
				JSONData: []byte(`{"hostname":"` + hostname + `","path":"/sql/1.0/warehouses/abc","authenticationMethod":"` + method + `"}`),
			}
		}

		instance, err := NewSampleDatasource(context.Background(), settings("adb-1.2.azuredatabricks.net"))
		if err != nil {
			t.Fatalf("%s: a Databricks workspace host should be accepted: %v", method, err)
		}
		instance.(*Datasource).Dispose()

		if _, err := NewSampleDatasource(context.Background(), settings("attacker.example.com")); err == nil {
			t.Fatalf("%s: expected an error for an untrusted host", method)
		}
	}
}
