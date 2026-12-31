package syslog

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/victorialogs"
)

const (
	// MaxMessageBytes is the UTF-8 safe maximum byte length for a parsed syslog message.
	MaxMessageBytes = 16 * 1024

	maxHostnameBytes = 255
	maxAppNameBytes  = 64
	maxTopicTokens   = 16

	FormatRouterOS = "routeros"
	FormatRFC3164  = "rfc3164"
	FormatRFC5424  = "rfc5424"
	FormatRaw      = "raw"

	defaultTopic = "syslog"
)

// ErrEmptyMessage is returned when a syslog frame contains no non-whitespace content.
var ErrEmptyMessage = errors.New("empty syslog message")

// ParsedMessage holds structured metadata and sanitized payload extracted from a raw syslog frame.
type ParsedMessage struct {
	Timestamp time.Time // always UTC
	Hostname  string    // parsed syslog hostname, if any
	AppName   string    // RFC 5424 APP-NAME or RFC 3164 TAG, if any
	Facility  string    // RFC 5424 facility name ("kern".."local7") or "unknown"
	Severity  string    // canonical: "critical" | "error" | "warning" | "info" | "debug"
	Topic     string    // single primary non-severity topic for fast hits/stats/field_values
	Topics    []string  // deduplicated lowercased topic tokens in first-seen order
	Message   string    // UTF-8 sanitized, <= MaxMessageBytes
	Format    string    // "routeros" | "rfc3164" | "rfc5424" | "raw"
}

var facilityNames = [24]string{
	"kern", "user", "mail", "daemon",
	"auth", "syslog", "lpr", "news",
	"uucp", "cron", "authpriv", "ftp",
	"ntp", "audit", "alert", "clock",
	"local0", "local1", "local2", "local3",
	"local4", "local5", "local6", "local7",
}

var severityRank = map[string]int{
	victorialogs.SeverityCritical: 5,
	victorialogs.SeverityError:    4,
	victorialogs.SeverityWarning:  3,
	victorialogs.SeverityInfo:     2,
	victorialogs.SeverityDebug:    1,
}

// routerOSKeywords identifies known RouterOS topic and severity tokens used to distinguish
// RouterOS topic prefixes from hostnames when a frame omits the hostname or PRI/timestamp.
var routerOSKeywords = map[string]struct{}{
	"critical": {}, "error": {}, "warning": {}, "info": {}, "debug": {},
	"system": {}, "interface": {}, "bgp": {}, "ospf": {}, "firewall": {},
	"pppoe": {}, "ppp": {}, "dhcp": {}, "wireless": {}, "dns": {},
	"health": {}, "ipsec": {}, "l2tp": {}, "ssh": {}, "account": {},
	"caps": {}, "ups": {}, "raw": {}, "script": {}, "ntp": {},
	"route": {}, "hotspot": {}, "certificate": {}, "wireguard": {}, "bridge": {},
	"mpls": {}, "vrrp": {}, "snmp": {}, "radius": {}, "ovpn": {},
	"sstp": {}, "e-mail": {}, "fetch": {}, "watchdog": {}, "lte": {},
	"lora": {}, "container": {}, "iot": {}, "mqtt": {}, "store": {},
	"smb": {}, "tftp": {}, "web-proxy": {}, "bfd": {}, "rip": {},
	"pim": {}, "igmp": {}, "mme": {}, "dude": {}, "tr069": {},
	"zerotier": {}, "vxlan": {}, "vpls": {}, "ldp": {}, "rsvp": {},
	"gsm": {}, "gps": {}, "poe-out": {}, "sfp": {}, "switch": {},
	"vlan": {}, "dot1x": {}, "macsec": {}, "nat": {}, "mangle": {},
	"filter": {},
}

// Parse decodes RFC 5424, RFC 3164 (with or without hostname), RouterOS ISO-8601,
// RouterOS remote-log-format=default, and raw syslog payloads into a canonical ParsedMessage.
func Parse(raw []byte, receivedAt time.Time, _ string) (ParsedMessage, error) {
	trimmed := bytes.TrimRight(raw, "\r\n\x00")
	if len(trimmed) == 0 {
		return ParsedMessage{}, ErrEmptyMessage
	}

	line := strings.ReplaceAll(strings.ToValidUTF8(string(trimmed), "\uFFFD"), "\x00", "")
	if strings.TrimSpace(line) == "" {
		return ParsedMessage{}, ErrEmptyMessage
	}

	ref := receivedAt.UTC()
	if ref.IsZero() {
		ref = time.Now().UTC()
	}

	facility := "unknown"
	priSeverity := ""
	hasPRI := false
	rest := line

	if pri, after, ok := parsePRI(line); ok {
		hasPRI = true
		facility = facilityNames[pri>>3]
		priSeverity = severityFromPRI(pri & 7)
		rest = after
	}

	if hasPRI && strings.HasPrefix(rest, "1 ") {
		return parseRFC5424(rest[2:], ref, facility, priSeverity), nil
	}

	return parseLegacyOrRouterOS(rest, ref, hasPRI, facility, priSeverity), nil
}

func parsePRI(s string) (int, string, bool) {
	if len(s) < 3 || s[0] != '<' {
		return 0, s, false
	}
	limit := min(len(s), 5)
	closeIdx := strings.IndexByte(s[1:limit], '>')
	if closeIdx <= 0 {
		return 0, s, false
	}
	closeIdx++ // offset for s[1:]
	pri := 0
	for i := 1; i < closeIdx; i++ {
		ch := s[i]
		if ch < '0' || ch > '9' {
			return 0, s, false
		}
		pri = pri*10 + int(ch-'0')
	}
	if pri < 0 || pri > 191 {
		return 0, s, false
	}
	return pri, s[closeIdx+1:], true
}

func severityFromPRI(code int) string {
	switch {
	case code <= 2:
		return victorialogs.SeverityCritical
	case code == 3:
		return victorialogs.SeverityError
	case code == 4:
		return victorialogs.SeverityWarning
	case code <= 6:
		return victorialogs.SeverityInfo
	default:
		return victorialogs.SeverityDebug
	}
}

func parseRFC5424(rest string, ref time.Time, facility, priSeverity string) ParsedMessage {
	tsTok, after := nextSpaceToken(rest)
	hostTok, after := nextSpaceToken(after)
	appTok, after := nextSpaceToken(after)
	_, after = nextSpaceToken(after) // PROCID
	_, after = nextSpaceToken(after) // MSGID

	ts := ref
	if tsTok != "" && tsTok != "-" {
		if parsedTS, ok := parseISO8601Value(tsTok); ok {
			ts = parsedTS
		}
	}

	hostname := nilValue(hostTok)
	appName := nilValue(appTok)
	msg := skipStructuredData(after)
	msg = strings.TrimPrefix(msg, "\xEF\xBB\xBF")

	var topics []string
	if tok, tail := nextSpaceToken(msg); tok != "" {
		if extracted, ok := parseRouterOSTopicPrefix(tok); ok {
			topics = extracted
			msg = tail
		}
	}

	return finalizeParsedMessage(ts, hostname, appName, facility, priSeverity, topics, msg, FormatRFC5424)
}

func parseLegacyOrRouterOS(rest string, ref time.Time, hasPRI bool, facility, priSeverity string) ParsedMessage {
	trimmedRest := strings.TrimLeft(rest, " ")
	ts := ref
	hasTimestamp := false

	if parsedTS, after, ok := consumeISO8601Prefix(trimmedRest); ok {
		ts = parsedTS
		trimmedRest = after
		hasTimestamp = true
	} else if parsedTS, after, ok := consumeRFC3164Timestamp(trimmedRest, ref); ok {
		ts = parsedTS
		trimmedRest = after
		hasTimestamp = true
	}

	var (
		hostname string
		appName  string
		topics   []string
		msg      string
		format   string
	)

	if hasTimestamp {
		tok1, after1 := nextSpaceToken(trimmedRest)
		if extracted, ok := parseRouterOSTopicPrefix(tok1); ok {
			topics = extracted
			msg = after1
			format = FormatRouterOS
		} else if app, ok := parseRFC3164Tag(tok1); ok {
			appName = app
			msg = after1
			format = FormatRFC3164
		} else if tok1 != "" {
			hostname = tok1
			if after1 == "" {
				format = FormatRFC3164
			} else {
				tok2, after2 := nextSpaceToken(after1)
				if extracted, ok := parseRouterOSTopicPrefix(tok2); ok {
					topics = extracted
					msg = after2
					format = FormatRouterOS
				} else if app, ok := parseRFC3164Tag(tok2); ok {
					appName = app
					msg = after2
					format = FormatRFC3164
				} else {
					msg = after1
					format = FormatRFC3164
				}
			}
		} else {
			format = FormatRFC3164
		}
	} else {
		tok1, after1 := nextSpaceToken(trimmedRest)
		if extracted, ok := parseRouterOSTopicPrefix(tok1); ok {
			topics = extracted
			msg = after1
			format = FormatRouterOS
		} else if hasPRI {
			if app, ok := parseRFC3164Tag(tok1); ok {
				appName = app
				msg = after1
				format = FormatRFC3164
			} else {
				msg = trimmedRest
				format = FormatRaw
			}
		} else {
			msg = trimmedRest
			format = FormatRaw
		}
	}

	return finalizeParsedMessage(ts, hostname, appName, facility, priSeverity, topics, msg, format)
}

func finalizeParsedMessage(ts time.Time, hostname, appName, facility, priSeverity string, topics []string, msg, format string) ParsedMessage {
	hostname = truncateUTF8(hostname, maxHostnameBytes)
	appName = truncateUTF8(appName, maxAppNameBytes)
	sev := resolveSeverity(topics, priSeverity)
	primaryTopic := resolvePrimaryTopic(topics, sev, appName)
	return ParsedMessage{
		Timestamp: ts.UTC(),
		Hostname:  hostname,
		AppName:   appName,
		Facility:  facility,
		Severity:  sev,
		Topic:     primaryTopic,
		Topics:    topics,
		Message:   truncateUTF8(msg, MaxMessageBytes),
		Format:    format,
	}
}

func resolveSeverity(topics []string, priSeverity string) string {
	bestSev := ""
	bestRank := 0
	for _, tok := range topics {
		if rank := severityRank[tok]; rank > bestRank {
			bestRank = rank
			bestSev = tok
		}
	}
	if bestSev != "" {
		return bestSev
	}
	if priSeverity != "" {
		return priSeverity
	}
	return victorialogs.SeverityInfo
}

func resolvePrimaryTopic(topics []string, severity, appName string) string {
	for _, tok := range topics {
		if _, isSev := severityRank[tok]; !isSev {
			return tok
		}
	}
	if len(topics) > 0 && severity != "" {
		return severity
	}
	if sanitized := sanitizeTopicToken(appName); sanitized != "" {
		return sanitized
	}
	return defaultTopic
}

func sanitizeTopicToken(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), 24))
	for i := 0; i < len(raw) && b.Len() < 24; i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func parseRouterOSTopicPrefix(tok string) ([]string, bool) {
	if tok == "" {
		return nil, false
	}
	hasColon := strings.HasSuffix(tok, ":")
	clean := strings.TrimSuffix(tok, ":")
	if clean == "" {
		return nil, false
	}

	if strings.Count(clean, ",") >= maxTopicTokens {
		return nil, false
	}

	parts := strings.Split(clean, ",")
	if len(parts) == 1 && !hasColon {
		return nil, false
	}

	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	hasKeyword := false

	for _, part := range parts {
		if len(part) == 0 || len(part) > 24 {
			return nil, false
		}
		lower := strings.ToLower(part)
		for i := 0; i < len(lower); i++ {
			ch := lower[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-') {
				return nil, false
			}
		}
		if _, ok := routerOSKeywords[lower]; ok {
			hasKeyword = true
		}
		if _, dup := seen[lower]; !dup {
			seen[lower] = struct{}{}
			out = append(out, lower)
		}
	}

	if !hasKeyword {
		return nil, false
	}
	return out, true
}

func parseRFC3164Tag(tok string) (string, bool) {
	if len(tok) < 2 || !strings.HasSuffix(tok, ":") {
		return "", false
	}
	base := tok[:len(tok)-1]
	if idx := strings.IndexByte(base, '['); idx >= 0 {
		if !strings.HasSuffix(base, "]") || idx == 0 {
			return "", false
		}
		base = base[:idx]
	}
	if base == "" {
		return "", false
	}
	// Reject tokens containing ':' (such as IPv6 literals) or control chars.
	for i := 0; i < len(base); i++ {
		ch := base[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '_' || ch == '-' || ch == '.' || ch == '/') {
			return "", false
		}
	}
	return base, true
}

func consumeISO8601Prefix(s string) (time.Time, string, bool) {
	if len(s) < 19 || s[4] != '-' || s[7] != '-' || (s[10] != 'T' && s[10] != ' ') || s[13] != ':' || s[16] != ':' {
		return time.Time{}, s, false
	}
	end := len(s)
	if s[10] == 'T' {
		if idx := strings.IndexByte(s, ' '); idx >= 0 {
			end = idx
		}
	} else {
		if idx := strings.IndexByte(s[11:], ' '); idx >= 0 {
			end = 11 + idx
		}
	}
	ts, ok := parseISO8601Value(s[:end])
	if !ok {
		return time.Time{}, s, false
	}
	after := ""
	if end < len(s) {
		after = strings.TrimLeft(s[end:], " ")
	}
	return ts, after, true
}

func parseISO8601Value(raw string) (time.Time, bool) {
	if len(raw) < 19 {
		return time.Time{}, false
	}
	normalized := raw
	if normalized[10] == ' ' {
		normalized = normalized[:10] + "T" + normalized[11:]
	}
	// Fast path: RFC3339 / RFC3339Nano (handles Z, +HH:MM, and variable fractional digits).
	if t, err := time.Parse(time.RFC3339Nano, normalized); err == nil {
		return t.UTC(), true
	}
	// Fallback: no-colon numeric offset (+0200 / -0500) with optional fractional digits.
	if t, err := time.Parse("2006-01-02T15:04:05.999999999-0700", normalized); err == nil {
		return t.UTC(), true
	}
	// Fallback: no timezone suffix, interpreted as UTC.
	if t, err := time.Parse("2006-01-02T15:04:05.999999999", normalized); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func consumeRFC3164Timestamp(s string, ref time.Time) (time.Time, string, bool) {
	if len(s) < 15 {
		return time.Time{}, s, false
	}
	if len(s) > 15 && s[15] != ' ' {
		return time.Time{}, s, false
	}
	tsStr := s[:15]
	// Quick structural guard: "Mon DD HH:MM:SS"
	if tsStr[3] != ' ' || tsStr[6] != ' ' || tsStr[9] != ':' || tsStr[12] != ':' {
		return time.Time{}, s, false
	}

	year := ref.Year()
	t, err := parseBSDWithYear(year, tsStr)
	if err != nil {
		// Handle Feb 29 when ref is in a non-leap year (e.g. Jan 1 after a leap year).
		if tPrev, prevErr := parseBSDWithYear(year-1, tsStr); prevErr == nil {
			t = tPrev
		} else if tNext, nextErr := parseBSDWithYear(year+1, tsStr); nextErr == nil {
			t = tNext
		} else {
			return time.Time{}, s, false
		}
	} else {
		if t.Sub(ref) > 180*24*time.Hour {
			if shifted, shiftErr := parseBSDWithYear(year-1, tsStr); shiftErr == nil {
				t = shifted
			}
		} else if ref.Sub(t) > 180*24*time.Hour {
			if shifted, shiftErr := parseBSDWithYear(year+1, tsStr); shiftErr == nil {
				t = shifted
			}
		}
	}

	after := ""
	if len(s) > 15 {
		after = strings.TrimLeft(s[15:], " ")
	}
	return t.UTC(), after, true
}

func parseBSDWithYear(year int, tsStr string) (time.Time, error) {
	return time.Parse("2006 Jan _2 15:04:05", strconv.Itoa(year)+" "+tsStr)
}

func skipStructuredData(s string) string {
	if s == "" {
		return ""
	}
	if s == "-" {
		return ""
	}
	if strings.HasPrefix(s, "- ") {
		return s[2:]
	}
	if s[0] != '[' {
		return s
	}

	i := 0
	for i < len(s) && s[i] == '[' {
		i++ // skip '['
		inQuotes := false
		closed := false
		for i < len(s) {
			ch := s[i]
			if inQuotes {
				if ch == '\\' {
					i += 2
					continue
				}
				if ch == '"' {
					inQuotes = false
				}
				i++
				continue
			}
			if ch == '"' {
				inQuotes = true
				i++
				continue
			}
			if ch == ']' {
				i++
				closed = true
				break
			}
			i++
		}
		if !closed {
			return s
		}
	}

	if i == len(s) {
		return ""
	}
	if s[i] == ' ' {
		return s[i+1:]
	}
	return s
}

func nextSpaceToken(s string) (string, string) {
	s = strings.TrimLeft(s, " ")
	if s == "" {
		return "", ""
	}
	idx := strings.IndexByte(s, ' ')
	if idx < 0 {
		return s, ""
	}
	return s[:idx], strings.TrimLeft(s[idx+1:], " ")
}

func nilValue(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
