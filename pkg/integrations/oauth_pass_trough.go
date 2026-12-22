package integrations

import (
	"context"
	"errors"
	"strings"
)

type passThroughTokenKey struct{}

// ContextWithPassThroughToken stores the signed-in user's OAuth identity header (as forwarded by Grafana) in the context.
// Grafana forwards the header only when the data source has oauthPassThru set: https://grafana.com/developers/plugin-tools/how-to-guides/data-source-plugins/add-authentication-for-data-source-plugins#forward-oauth-identity-for-the-logged-in-user
func ContextWithPassThroughToken(ctx context.Context, authorizationHeader string) context.Context {
	return context.WithValue(ctx, passThroughTokenKey{}, authorizationHeader)
}

// PassThroughToken returns the signed-in user's OAuth access token without the "Bearer " prefix.
func PassThroughToken(ctx context.Context) (string, error) {
	header, _ := ctx.Value(passThroughTokenKey{}).(string)
	token := strings.TrimSpace(header)
	const scheme = "bearer"
	if len(token) >= len(scheme) && strings.EqualFold(token[:len(scheme)], scheme) && (len(token) == len(scheme) || token[len(scheme)] == ' ') {
		token = strings.TrimSpace(token[len(scheme):])
	}
	if token == "" {
		return "", errors.New("OAuth pass-through token is missing; the user must be signed in with OAuth")
	}
	return token, nil
}
