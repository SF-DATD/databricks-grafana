package plugin

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
)

// passThroughAllowedHostsEnv lets Grafana server admins allow additional pass-through hosts, e.g. a custom domain
// in front of a Databricks workspace. Grafana passes it to the plugin from grafana.ini:
//
//	[plugin.mullerpeter-databricks-datasource]
//	pass_through_allowed_hosts = data.example.com, *.corp.example.com
//
// It is deliberately not a datasource setting: whoever can edit the datasource must not be able to widen it.
const passThroughAllowedHostsEnv = "GF_PLUGIN_PASS_THROUGH_ALLOWED_HOSTS"

// passThroughHostSuffixes are the Databricks workspace domains users' OAuth tokens may always be sent to.
var passThroughHostSuffixes = []string{
	".azuredatabricks.net",
	".databricks.azure.cn",
	".azuredatabricks.us",
	".cloud.databricks.com",
	".gcp.databricks.com",
	".cloud.databricks.us",
	".cloud.databricks.mil",
}

var hostnamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// parseAllowedHosts parses a comma-separated list of exact hostnames and "*.domain" wildcards (matching subdomains
// only). Invalid entries are logged and ignored.
func parseAllowedHosts(value string) []string {
	var hosts []string
	for _, entry := range strings.Split(value, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if !hostnamePattern.MatchString(strings.TrimPrefix(entry, "*.")) {
			log.DefaultLogger.Warn("Ignoring invalid pass-through allowed host; use a hostname or *.domain", "entry", entry)
			continue
		}
		hosts = append(hosts, entry)
	}
	return hosts
}

func isAllowedPassThroughHost(host string, extraAllowedHosts []string) bool {
	for _, suffix := range passThroughHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	for _, allowed := range extraAllowedHosts {
		if strings.HasPrefix(allowed, "*.") {
			if strings.HasSuffix(host, allowed[1:]) {
				return true
			}
		} else if host == allowed {
			return true
		}
	}
	return false
}

// validatePassThroughHostname makes sure users' OAuth tokens are only sent over HTTPS to a Databricks workspace,
// or to a host a Grafana server admin allowed, so whoever can edit the datasource cannot redirect them elsewhere.
func validatePassThroughHostname(hostname string, extraAllowedHosts []string) error {
	host := strings.ToLower(strings.TrimPrefix(hostname, "https://"))
	if !hostnamePattern.MatchString(host) {
		return fmt.Errorf("OAuth pass-through requires a plain Databricks workspace hostname over HTTPS, got %q", hostname)
	}
	if isAllowedPassThroughHost(host, extraAllowedHosts) {
		return nil
	}
	return fmt.Errorf("OAuth pass-through only sends user tokens to Databricks workspace hosts (%s) "+
		"or hosts a Grafana admin allows with pass_through_allowed_hosts in the [plugin.mullerpeter-databricks-datasource] "+
		"section of grafana.ini, got %q",
		strings.Join(passThroughHostSuffixes, ", "), hostname)
}
