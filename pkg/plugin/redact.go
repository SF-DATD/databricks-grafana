package plugin

import (
	"fmt"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// redactedPrefixMax is how many leading characters of a secret are kept in logs, to tell secrets apart when
// debugging. At most a quarter of a secret is ever shown.
const redactedPrefixMax = 8

var authSchemes = []string{"Bearer", "Basic", "Token"}

// sensitiveHeaderParts marks headers whose values are credentials, matched case-insensitively against the key.
var sensitiveHeaderParts = []string{"authorization", "token", "cookie", "secret", "key", "session", "password", "x-grafana-id"}

// redactSecret keeps the auth scheme (e.g. "Bearer") and a short prefix of a secret, e.g.
// "Bearer eyJhbGci...[redacted, 1240 chars]".
func redactSecret(value string) string {
	if value == "" {
		return ""
	}
	if scheme, credential, ok := strings.Cut(value, " "); ok {
		for _, known := range authSchemes {
			if strings.EqualFold(scheme, known) {
				return scheme + " " + redactSecret(credential)
			}
		}
	}
	runes := []rune(value)
	keep := min(redactedPrefixMax, len(runes)/4)
	return fmt.Sprintf("%s...[redacted, %d chars]", string(runes[:keep]), len(runes))
}

func isSensitiveHeader(key string) bool {
	key = strings.ToLower(key)
	for _, part := range sensitiveHeaderParts {
		if strings.Contains(key, part) {
			return true
		}
	}
	return false
}

// redactHeaders returns a copy of the headers with credential values redacted.
func redactHeaders(headers map[string]string) map[string]string {
	if headers == nil {
		return nil
	}
	redacted := make(map[string]string, len(headers))
	for key, value := range headers {
		if isSensitiveHeader(key) {
			value = redactSecret(value)
		}
		redacted[key] = value
	}
	return redacted
}

func redactSecureJSONData(data map[string]string) map[string]string {
	if data == nil {
		return nil
	}
	redacted := make(map[string]string, len(data))
	for key, value := range data {
		redacted[key] = redactSecret(value)
	}
	return redacted
}

// redactPluginContext returns a copy of the plugin context with decrypted secrets redacted.
func redactPluginContext(pCtx backend.PluginContext) backend.PluginContext {
	if pCtx.DataSourceInstanceSettings != nil {
		settings := *pCtx.DataSourceInstanceSettings
		settings.DecryptedSecureJSONData = redactSecureJSONData(settings.DecryptedSecureJSONData)
		pCtx.DataSourceInstanceSettings = &settings
	}
	if pCtx.AppInstanceSettings != nil {
		settings := *pCtx.AppInstanceSettings
		settings.DecryptedSecureJSONData = redactSecureJSONData(settings.DecryptedSecureJSONData)
		pCtx.AppInstanceSettings = &settings
	}
	return pCtx
}

// redactedQueryDataRequest returns a copy of the request that is safe to log.
func redactedQueryDataRequest(req *backend.QueryDataRequest) *backend.QueryDataRequest {
	return &backend.QueryDataRequest{
		PluginContext: redactPluginContext(req.PluginContext),
		Headers:       redactHeaders(req.Headers),
		Queries:       req.Queries,
	}
}

// redactedCheckHealthRequest returns a copy of the request that is safe to log.
func redactedCheckHealthRequest(req *backend.CheckHealthRequest) *backend.CheckHealthRequest {
	return &backend.CheckHealthRequest{
		PluginContext: redactPluginContext(req.PluginContext),
		Headers:       redactHeaders(req.Headers),
	}
}
