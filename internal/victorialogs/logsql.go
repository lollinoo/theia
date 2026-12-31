package victorialogs

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxFilterDeviceIDs = 5000
	maxFilterListItems = 64
	maxFilterTokenLen  = 64
	maxSearchRunes     = 256
	maxRegexBytes      = 256
	maxQueryLimitCap   = 10000
	defaultTopStatsLim = 10
	maxTopStatsLimit   = 200
)

var topicTokenPattern = regexp.MustCompile(`^[a-z0-9._-]+$`)

// quoteLogsQLString safely quotes a string literal for LogsQL by enforcing valid
// UTF-8, stripping NUL bytes, and escaping quotes, backslashes, and control bytes.
func quoteLogsQLString(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 0x00:
			continue
		case c == '\\':
			b.WriteString(`\\`)
		case c == '"':
			b.WriteString(`\"`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20:
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// BuildFilterLogsQL compiles a structured LogQueryFilter into an injection-safe
// LogsQL filter expression (without trailing pipes).
func BuildFilterLogsQL(filter LogQueryFilter) (string, error) {
	sourceTypes, err := validateSourceTypes(filter.SourceTypes)
	if err != nil {
		return "", err
	}

	clauses := make([]string, 0, 9)
	clauses = append(clauses, buildExactOrInClause("source_type", sourceTypes))

	if len(filter.DeviceIDs) > 0 {
		deviceIDs, err := validateDeviceIDs(filter.DeviceIDs)
		if err != nil {
			return "", err
		}
		if len(deviceIDs) > 0 {
			clauses = append(clauses, buildExactOrInClause("device_id", deviceIDs))
		}
	}

	if len(filter.Vendors) > 0 {
		vendors, err := validateVendors(filter.Vendors)
		if err != nil {
			return "", err
		}
		if len(vendors) > 0 {
			clauses = append(clauses, buildExactOrInClause("vendor", vendors))
		}
	}

	if len(filter.Severities) > 0 {
		severities, err := validateSeverities(filter.Severities)
		if err != nil {
			return "", err
		}
		if len(severities) > 0 {
			clauses = append(clauses, buildExactOrInClause("severity", severities))
		}
	}

	if len(filter.Topics) > 0 {
		topics, err := validateTopics(filter.Topics)
		if err != nil {
			return "", err
		}
		if len(topics) > 0 {
			clauses = append(clauses, buildTopicsClause(topics))
		}
	}

	if ip := strings.TrimSpace(filter.SourceIP); ip != "" {
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return "", fmt.Errorf("invalid source_ip %q: %w", ip, err)
		}
		clauses = append(clauses, "source_ip:="+quoteLogsQLString(addr.Unmap().String()))
	}

	if search := strings.TrimSpace(filter.Search); search != "" {
		if utf8.RuneCountInString(search) > maxSearchRunes {
			return "", fmt.Errorf("search exceeds maximum length of %d characters", maxSearchRunes)
		}
		clauses = append(clauses, "_msg:i("+quoteLogsQLString(search)+")")
	}

	if inc := strings.TrimSpace(filter.IncludeRegex); inc != "" {
		pattern, err := validateCaseInsensitiveRegex("include_regex", inc)
		if err != nil {
			return "", err
		}
		clauses = append(clauses, "_msg:~"+quoteLogsQLString(pattern))
	}

	if exc := strings.TrimSpace(filter.ExcludeRegex); exc != "" {
		pattern, err := validateCaseInsensitiveRegex("exclude_regex", exc)
		if err != nil {
			return "", err
		}
		clauses = append(clauses, "NOT _msg:~"+quoteLogsQLString(pattern))
	}

	return strings.Join(clauses, " "), nil
}

// BuildQueryLogsQL builds a LogsQL query with deterministic _time ordering and
// limit+1 row fetching so callers can determine HasMore accurately.
func BuildQueryLogsQL(filter LogQueryFilter, limit int, direction string) (string, error) {
	filterExpr, err := BuildFilterLogsQL(filter)
	if err != nil {
		return "", err
	}
	if limit <= 0 {
		limit = DefaultQueryLimit
	}
	if limit > maxQueryLimitCap {
		return "", fmt.Errorf("limit must be <= %d", maxQueryLimitCap)
	}

	dir := strings.ToLower(strings.TrimSpace(direction))
	switch dir {
	case "", "desc":
		dir = "desc"
	case "asc":
	default:
		return "", fmt.Errorf("invalid direction %q: must be asc or desc", direction)
	}

	return fmt.Sprintf("%s | sort by (_time %s) limit %d", filterExpr, dir, limit+1), nil
}

// BuildTopStatsLogsQL builds a LogsQL top-N count aggregation over an allowlisted field.
func BuildTopStatsLogsQL(filter LogQueryFilter, field string, limit int) (string, error) {
	filterExpr, err := BuildFilterLogsQL(filter)
	if err != nil {
		return "", err
	}
	safeField, err := allowlistedField(field)
	if err != nil {
		return "", err
	}
	if limit <= 0 {
		limit = defaultTopStatsLim
	}
	if limit > maxTopStatsLimit {
		return "", fmt.Errorf("top stats limit must be <= %d", maxTopStatsLimit)
	}

	return fmt.Sprintf("%s | stats by (%s) count() as count | sort by (count desc) | limit %d", filterExpr, safeField, limit), nil
}

// BuildSeverityStatsLogsQL builds a LogsQL stats aggregation grouped by severity.
func BuildSeverityStatsLogsQL(filter LogQueryFilter) (string, error) {
	filterExpr, err := BuildFilterLogsQL(filter)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s | stats by (severity) count() as count", filterExpr), nil
}

func allowlistedGroupBy(groupBy string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(groupBy)) {
	case "", "topic":
		return "topic", nil
	case "severity":
		return "severity", nil
	case "device_id":
		return "device_id", nil
	case "vendor":
		return "vendor", nil
	default:
		return "", fmt.Errorf("invalid group_by %q", groupBy)
	}
}

func allowlistedField(field string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(field)) {
	case "topic":
		return "topic", nil
	case "device_id":
		return "device_id", nil
	case "vendor":
		return "vendor", nil
	case "severity":
		return "severity", nil
	default:
		return "", fmt.Errorf("invalid field %q", field)
	}
}

func validateSourceTypes(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("source_types must not be empty")
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		v := strings.ToLower(strings.TrimSpace(item))
		switch v {
		case SourceTypeSyslog, SourceTypeTheiaBackend:
		default:
			return nil, fmt.Errorf("invalid source_type %q", item)
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out, nil
}

func validateDeviceIDs(raw []string) ([]string, error) {
	if len(raw) > maxFilterDeviceIDs {
		return nil, fmt.Errorf("device_ids exceeds maximum of %d items", maxFilterDeviceIDs)
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		v := strings.ToLower(strings.TrimSpace(item))
		if v == "" {
			continue
		}
		if !isCanonicalUUID(v) {
			return nil, fmt.Errorf("invalid device_id %q", item)
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out, nil
}

func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func validateVendors(raw []string) ([]string, error) {
	if len(raw) > maxFilterListItems {
		return nil, fmt.Errorf("vendors exceeds maximum of %d items", maxFilterListItems)
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		v := strings.ToLower(strings.TrimSpace(item))
		if v == "" {
			continue
		}
		if utf8.RuneCountInString(v) > maxFilterTokenLen {
			return nil, fmt.Errorf("vendor %q exceeds maximum length of %d", item, maxFilterTokenLen)
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out, nil
}

func validateSeverities(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		v := strings.ToLower(strings.TrimSpace(item))
		if v == "" {
			continue
		}
		switch v {
		case SeverityCritical, SeverityError, SeverityWarning, SeverityInfo, SeverityDebug:
		default:
			return nil, fmt.Errorf("invalid severity %q", item)
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out, nil
}

func validateTopics(raw []string) ([]string, error) {
	if len(raw) > maxFilterListItems {
		return nil, fmt.Errorf("topics exceeds maximum of %d items", maxFilterListItems)
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		v := strings.ToLower(strings.TrimSpace(item))
		if v == "" {
			continue
		}
		if len(v) > maxFilterTokenLen || !topicTokenPattern.MatchString(v) {
			return nil, fmt.Errorf("invalid topic %q", item)
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out, nil
}

func validateCaseInsensitiveRegex(name, raw string) (string, error) {
	if len(raw) > maxRegexBytes {
		return "", fmt.Errorf("%s exceeds maximum length of %d bytes", name, maxRegexBytes)
	}
	pattern := "(?i:" + raw + ")"
	if _, err := regexp.Compile(pattern); err != nil {
		return "", fmt.Errorf("invalid %s: %w", name, err)
	}
	return pattern, nil
}

func buildExactOrInClause(field string, values []string) string {
	if len(values) == 1 {
		return field + ":=" + quoteLogsQLString(values[0])
	}
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = quoteLogsQLString(v)
	}
	return field + ":in(" + strings.Join(quoted, ",") + ")"
}

func buildTopicsClause(topics []string) string {
	escaped := make([]string, len(topics))
	for i, t := range topics {
		escaped[i] = regexp.QuoteMeta(t)
	}
	regex := "(?:^|,)(?:" + strings.Join(escaped, "|") + ")(?:,|$)"
	return "(" + buildExactOrInClause("topic", topics) + " OR topics:~" + quoteLogsQLString(regex) + ")"
}
