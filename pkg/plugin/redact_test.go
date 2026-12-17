package plugin

import "testing"

func TestRedactSecret(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"testsecret0123456789abcdefghijklmnop", "testsecr...[redacted, 36 chars]"},
		{"abcd1234", "ab...[redacted, 8 chars]"},
		{"abc", "...[redacted, 3 chars]"},
		{"Bearer testsecret0123456789abcdefghijklmnop", "Bearer testsecr...[redacted, 36 chars]"},
		{"bearer abcd1234", "bearer ab...[redacted, 8 chars]"},
		{"Basic dXNlcjpwYXNzd29yZA==", "Basic dXNlc...[redacted, 20 chars]"},
		{"not a scheme value", "not ...[redacted, 18 chars]"},
		{"ééééééééééééééééé", "éééé...[redacted, 17 chars]"},
	}
	for _, c := range cases {
		if got := redactSecret(c.in); got != c.want {
			t.Errorf("redactSecret(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRedactHeadersOnlyRedactsSensitiveHeaders(t *testing.T) {
	headers := map[string]string{
		"Authorization":        "Bearer testsecret0123456789abcdefghijklmnop",
		"http_Authorization":   "Bearer testsecret0123456789abcdefghijklmnop",
		"http_X-Id-Token":      "testsecret0123456789abcdefghijklmnop",
		"http_Cookie":          "testsecret0123456789abcdefghijklmnop",
		"http_X-Grafana-Id":    "testsecret0123456789abcdefghijklmnop",
		"http_X-Api-Key":       "testsecret0123456789abcdefghijklmnop",
		"http_X-Client-Secret": "testsecret0123456789abcdefghijklmnop",
		"http_X-Dashboard-Uid": "dashboard-uid",
		"FromAlert":            "true",
	}

	redacted := redactHeaders(headers)

	for key, value := range redacted {
		switch key {
		case "http_X-Dashboard-Uid", "FromAlert":
			if value != headers[key] {
				t.Errorf("%s should be kept as is, got %q", key, value)
			}
		default:
			if value == headers[key] {
				t.Errorf("%s should be redacted, got %q", key, value)
			}
		}
	}
	if headers["Authorization"] != "Bearer testsecret0123456789abcdefghijklmnop" {
		t.Fatal("redactHeaders must not modify its input")
	}
}
