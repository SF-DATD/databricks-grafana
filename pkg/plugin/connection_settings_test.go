package plugin

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseConnectionSettingsAppliesAllFields(t *testing.T) {
	raw := json.RawMessage(`{
		"maxOpenConns": "5",
		"maxIdleConns": "3",
		"connMaxLifetime": "120",
		"connMaxIdleTime": "60",
		"retries": "7",
		"retryBackoff": "2",
		"maxRetryDuration": "90",
		"timeout": "45",
		"maxRows": "500"
	}`)

	got := parseConnectionSettings(raw)

	want := ConnectionSettings{
		MaxOpenConns:     5,
		MaxIdleConns:     3,
		ConnMaxLifetime:  120 * time.Second,
		ConnMaxIdleTime:  60 * time.Second,
		Retries:          7,
		RetryBackoff:     2 * time.Second,
		MaxRetryDuration: 90 * time.Second,
		Timeout:          45 * time.Second,
		MaxRows:          500,
	}
	if got != want {
		t.Fatalf("parseConnectionSettings() = %+v, want %+v", got, want)
	}
}

func TestParseConnectionSettingsDefaults(t *testing.T) {
	got := parseConnectionSettings(json.RawMessage(`{}`))

	want := ConnectionSettings{
		MaxOpenConns:     0,
		MaxIdleConns:     2,
		ConnMaxLifetime:  6 * time.Hour,
		ConnMaxIdleTime:  6 * time.Hour,
		Retries:          4,
		RetryBackoff:     1 * time.Second,
		MaxRetryDuration: 30 * time.Second,
		Timeout:          0,
		MaxRows:          10000,
	}
	if got != want {
		t.Fatalf("parseConnectionSettings() = %+v, want %+v", got, want)
	}
}

func TestParseConnectionSettingsAllowsZero(t *testing.T) {
	got := parseConnectionSettings(json.RawMessage(`{"retries": "0", "timeout": "0"}`))

	if got.Retries != 0 {
		t.Errorf("Retries = %d, want 0", got.Retries)
	}
	if got.Timeout != 0 {
		t.Errorf("Timeout = %v, want 0", got.Timeout)
	}
}
