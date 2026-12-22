package integrations

import (
	"context"
	"strings"
	"testing"
)

func TestPassThroughToken(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{name: "bearer prefix", header: "Bearer abc", want: "abc"},
		{name: "lowercase bearer prefix", header: "bearer abc", want: "abc"},
		{name: "bare token", header: "abc", want: "abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PassThroughToken(ContextWithPassThroughToken(context.Background(), tt.header))
			if err != nil {
				t.Fatalf("PassThroughToken: %v", err)
			}
			if got != tt.want {
				t.Errorf("PassThroughToken = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPassThroughTokenMissing(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"no header":    context.Background(),
		"empty header": ContextWithPassThroughToken(context.Background(), ""),
		"only bearer":  ContextWithPassThroughToken(context.Background(), "Bearer "),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := PassThroughToken(ctx)
			if err == nil || !strings.Contains(err.Error(), "token is missing") {
				t.Errorf("PassThroughToken error = %v, want an error containing %q", err, "token is missing")
			}
		})
	}
}
