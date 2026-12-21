package plugin

import (
	"fmt"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func getIntervalString(duration time.Duration) string {
	parts := []string{}
	if hours := int(duration.Hours()); hours > 0 {
		parts = append(parts, fmt.Sprintf("%d HOURS", hours))
		duration -= time.Duration(hours) * time.Hour
	}
	if minutes := int(duration.Minutes()); minutes > 0 {
		parts = append(parts, fmt.Sprintf("%d MINUTES", minutes))
		duration -= time.Duration(minutes) * time.Minute
	}
	if seconds := int(duration.Seconds()); seconds > 0 {
		parts = append(parts, fmt.Sprintf("%d SECONDS", seconds))
		duration -= time.Duration(seconds) * time.Second
	}
	if milliseconds := int(duration.Milliseconds()); milliseconds > 0 {
		parts = append(parts, fmt.Sprintf("%d MILLISECONDS", milliseconds))
	}
	return strings.Join(parts, " ")
}

func replaceMacros(sqlQuery string, query backend.DataQuery) string {

	queryString := sqlQuery
	log.DefaultLogger.Info("Raw SQL Query selected", "query", queryString)

	interval_string := getIntervalString(query.Interval)

	var rgx = regexp.MustCompile(`\$__timeWindow\(([a-zA-Z0-9_.-]+)\)`)
	if rgx.MatchString(queryString) {
		log.DefaultLogger.Info("__timeWindow placeholder found")
		rs := rgx.FindStringSubmatch(queryString)
		timeColumnName := rs[1]
		queryString = rgx.ReplaceAllString(queryString, fmt.Sprintf("window(%s, '%s')", timeColumnName, interval_string))

		rgx = regexp.MustCompile(`\$__time\(([a-zA-Z0-9_.-]+)\)`)
		if rgx.MatchString(queryString) {
			log.DefaultLogger.Info("__time placeholder found")
			queryString = rgx.ReplaceAllString(queryString, "window.start")
		}

		rgx = regexp.MustCompile(`\$__value\(([a-zA-Z0-9_.-]+)\)`)
		if rgx.MatchString(queryString) {
			log.DefaultLogger.Info("__value placeholder found")
			rs = rgx.FindStringSubmatch(queryString)
			valueColumnName := rs[1]
			queryString = rgx.ReplaceAllString(queryString, fmt.Sprintf("avg(%s) AS value", valueColumnName))
		}
	} else {
		rgx = regexp.MustCompile(`\$__time\(([a-zA-Z0-9_.-]+)\)`)
		if rgx.MatchString(queryString) {
			log.DefaultLogger.Info("__time placeholder found")
			rs := rgx.FindStringSubmatch(queryString)
			timeColumnName := rs[1]
			queryString = rgx.ReplaceAllString(queryString, fmt.Sprintf("%s AS time", timeColumnName))
		}

		rgx = regexp.MustCompile(`\$__value\(([a-zA-Z0-9_.-]+)\)`)
		if rgx.MatchString(queryString) {
			log.DefaultLogger.Info("__value placeholder found")
			rs := rgx.FindStringSubmatch(queryString)
			valueColumnName := rs[1]
			queryString = rgx.ReplaceAllString(queryString, fmt.Sprintf("%s AS value", valueColumnName))
		}
	}

	type timeGroupMacroType struct {
		macro       string
		replacement string
	}

	timeGroupMacros := []timeGroupMacroType{
		{`\$__timeGroup\(([a-zA-Z0-9_.-]+),'([a-zA-Z0-9_.-]+)'\)`, "window(%s, '%s')"},
	}

	for _, timeGroupMacro := range timeGroupMacros {
		rgx = regexp.MustCompile(timeGroupMacro.macro)
		if rgx.MatchString(queryString) {
			rs := rgx.FindStringSubmatch(queryString)
			timeColumnName := rs[1]
			interval := rs[2]
			queryString = rgx.ReplaceAllString(queryString, fmt.Sprintf(timeGroupMacro.replacement, timeColumnName, interval))
		}

	}

	type timeFilterMacroType struct {
		macro       string
		replacement string
		from        string
		to          string
	}
	timefilterMacros := []timeFilterMacroType{
		{`\$__timeFilter\(([a-zA-Z0-9_.-]+)\)`, "%s BETWEEN '%s' AND '%s'", query.TimeRange.From.UTC().Format("2006-01-02 15:04:05"), query.TimeRange.To.UTC().Format("2006-01-02 15:04:05")},
		{`\$__unixEpochNanoFilter\(([a-zA-Z0-9_.-]+)\)`, "%s BETWEEN %s AND %s", fmt.Sprintf("%d", query.TimeRange.From.UnixNano()), fmt.Sprintf("%d", query.TimeRange.To.UnixNano())},
		{`\$__unixEpochFilter\(([a-zA-Z0-9_.-]+)\)`, "%s BETWEEN %s AND %s", fmt.Sprintf("%d", query.TimeRange.From.Unix()), fmt.Sprintf("%d", query.TimeRange.To.Unix())},
	}

	for _, timefilterMacro := range timefilterMacros {
		rgx = regexp.MustCompile(timefilterMacro.macro)
		if rgx.MatchString(queryString) {
			rs := rgx.FindStringSubmatch(queryString)
			timeColumnName := rs[1]
			timeRangeFilter := fmt.Sprintf(timefilterMacro.replacement,
				timeColumnName,
				timefilterMacro.from,
				timefilterMacro.to,
			)
			queryString = rgx.ReplaceAllString(queryString, timeRangeFilter)
		}
	}

	simpleMacros := map[string]string{
		"$__timeFrom()":          fmt.Sprintf("FROM_UNIXTIME(%d)", query.TimeRange.From.Unix()),
		"$__timeTo()":            fmt.Sprintf("FROM_UNIXTIME(%d)", query.TimeRange.To.Unix()),
		"$____interval_long":     interval_string,
		"$__unixEpochFrom()":     fmt.Sprintf("%d", query.TimeRange.From.Unix()),
		"$__unixEpochTo()":       fmt.Sprintf("%d", query.TimeRange.To.Unix()),
		"$__unixEpochNanoFrom()": fmt.Sprintf("%d", query.TimeRange.From.UnixNano()),
		"$__unixEpochNanoTo()":   fmt.Sprintf("%d", query.TimeRange.To.UnixNano()),

		// Backwards compatibility
		"'$__timeFrom'": fmt.Sprintf("'%s'", query.TimeRange.From.UTC().Format("2006-01-02 15:04:05")),
		"'$__timeTo'":   fmt.Sprintf("'%s'", query.TimeRange.To.UTC().Format("2006-01-02 15:04:05")),

		"$__timeFrom": fmt.Sprintf("'%s'", query.TimeRange.From.UTC().Format("2006-01-02 15:04:05")),
		"$__timeTo":   fmt.Sprintf("'%s'", query.TimeRange.To.UTC().Format("2006-01-02 15:04:05")),
		"$__interval": interval_string,
	}

	for macro, replacement := range simpleMacros {
		queryString = strings.ReplaceAll(queryString, macro, replacement)
	}

	return queryString
}

// splitSQLStatements splits a query at the semicolons that end each statement.
// Semicolons inside string literals, quoted identifiers and comments belong to the
// statement they appear in, so they do not split it.
func splitSQLStatements(query string) []string {
	var statements []string
	start := 0
	for i := 0; i < len(query); i++ {
		switch {
		case query[i] == ';':
			statements = append(statements, query[start:i])
			start = i + 1
		case query[i] == '\'' || query[i] == '"' || query[i] == '`' || strings.HasPrefix(query[i:], "--") || strings.HasPrefix(query[i:], "/*"):
			i = endOfLiteralOrComment(query, i)
		}
	}
	return append(statements, query[start:])
}

// endOfLiteralOrComment returns the index of the last character of the string literal,
// quoted identifier or comment that starts at start.
func endOfLiteralOrComment(query string, start int) int {
	if strings.HasPrefix(query[start:], "--") {
		if end := strings.IndexByte(query[start:], '\n'); end >= 0 {
			return start + end
		}
		return len(query) - 1
	}
	if strings.HasPrefix(query[start:], "/*") {
		if end := strings.Index(query[start+2:], "*/"); end >= 0 {
			return start + 2 + end + 1
		}
		return len(query) - 1
	}
	quote := query[start]
	for i := start + 1; i < len(query); i++ {
		switch {
		case query[i] == '\\' && quote != '`':
			i++
		case query[i] == quote:
			return i
		}
	}
	return len(query) - 1
}

// isBlankStatement reports whether a statement has no SQL in it, only whitespace and comments.
func isBlankStatement(statement string) bool {
	for i := 0; i < len(statement); {
		if strings.HasPrefix(statement[i:], "--") || strings.HasPrefix(statement[i:], "/*") {
			i = endOfLiteralOrComment(statement, i) + 1
			continue
		}
		r, size := utf8.DecodeRuneInString(statement[i:])
		if !unicode.IsSpace(r) {
			return false
		}
		i += size
	}
	return true
}
