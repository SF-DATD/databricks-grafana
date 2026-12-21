package integrations

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestClientCredentialsTokenSourceRefreshesEarly(t *testing.T) {
	tests := []struct {
		name      string
		expiresIn int
		wantCalls int32
	}{
		{name: "token valid for an hour is reused", expiresIn: 3600, wantCalls: 1},
		{name: "token expiring within five minutes is refreshed", expiresIn: 120, wantCalls: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"access_token":"token-%d","token_type":"Bearer","expires_in":%d}`, n, tt.expiresIn)
			}))
			defer server.Close()

			source := NewOauth2ClientCredentialsTokenSource("id", "secret", server.URL, []string{"scope"})
			for i := 0; i < 2; i++ {
				if _, err := source.Token(); err != nil {
					t.Fatalf("Token: %v", err)
				}
			}

			if got := calls.Load(); got != tt.wantCalls {
				t.Errorf("token endpoint called %d times, want %d", got, tt.wantCalls)
			}
		})
	}
}
