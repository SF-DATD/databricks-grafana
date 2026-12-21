package integrations

import (
	"context"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// tokenRefreshMargin renews tokens early, so queries started on a token's connection pool finish before it expires.
const tokenRefreshMargin = 5 * time.Minute

type clientCredentialsSource struct {
	config clientcredentials.Config
}

func (s clientCredentialsSource) Token() (*oauth2.Token, error) {
	return s.config.Token(context.Background())
}

// NewOauth2ClientCredentialsTokenSource returns a cached token source for an external OAuth client credentials endpoint.
func NewOauth2ClientCredentialsTokenSource(clientID, clientSecret, tokenURL string, scopes []string) oauth2.TokenSource {
	source := clientCredentialsSource{config: clientcredentials.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     tokenURL,
		Scopes:       scopes,
	}}
	return oauth2.ReuseTokenSourceWithExpiry(nil, source, tokenRefreshMargin)
}
