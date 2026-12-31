package syslog

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/victorialogs"
)

func TestParse_AllWireFormats(t *testing.T) {
	ref := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	t.Run("rfc5424 with structured data escaped quotes brackets and BOM", func(t *testing.T) {
		raw := "<134>1 2026-06-15T12:34:56.123456+02:00 core-rtr1 mikrotik 4210 ID47 " +
			`[meta@32473 note="a \"quoted\" ] value" path="c:\\"]` +
			`[origin@12345 ip="192.0.2.1"] ` +
			"\xEF\xBB\xBFsystem,error,critical: link down on ether1\r\n"

		got, err := Parse([]byte(raw), ref, "192.0.2.1")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if got.Format != FormatRFC5424 {
			t.Fatalf("Format = %q, want %q", got.Format, FormatRFC5424)
		}
		wantTS := time.Date(2026, 6, 15, 10, 34, 56, 123456000, time.UTC)
		if !got.Timestamp.Equal(wantTS) {
			t.Fatalf("Timestamp = %v, want %v", got.Timestamp, wantTS)
		}
		if got.Hostname != "core-rtr1" {
			t.Fatalf("Hostname = %q, want core-rtr1", got.Hostname)
		}
		if got.AppName != "mikrotik" {
			t.Fatalf("AppName = %q, want mikrotik", got.AppName)
		}
		if got.Facility != "local0" {
			t.Fatalf("Facility = %q, want local0", got.Facility)
		}
		if got.Severity != victorialogs.SeverityCritical {
			t.Fatalf("Severity = %q, want critical", got.Severity)
		}
		if got.Topic != "system" {
			t.Fatalf("Topic = %q, want system", got.Topic)
		}
		wantTopics := "system,error,critical"
		if strings.Join(got.Topics, ",") != wantTopics {
			t.Fatalf("Topics = %v, want %s", got.Topics, wantTopics)
		}
		if got.Message != "link down on ether1" {
			t.Fatalf("Message = %q, want %q", got.Message, "link down on ether1")
		}
	})

	t.Run("rfc5424 with NILVALUE fields", func(t *testing.T) {
		raw := "<131>1 - - - - - - \xEF\xBB\xBFplain payload after nils"
		got, err := Parse([]byte(raw), ref, "192.0.2.2")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if got.Format != FormatRFC5424 {
			t.Fatalf("Format = %q, want %q", got.Format, FormatRFC5424)
		}
		if !got.Timestamp.Equal(ref) {
			t.Fatalf("Timestamp = %v, want fallback %v", got.Timestamp, ref)
		}
		if got.Hostname != "" || got.AppName != "" {
			t.Fatalf("expected empty Hostname/AppName for NILVALUE, got host=%q app=%q", got.Hostname, got.AppName)
		}
		if got.Facility != "local0" || got.Severity != victorialogs.SeverityError {
			t.Fatalf("facility=%q severity=%q, want local0/error", got.Facility, got.Severity)
		}
		if got.Topic != "syslog" {
			t.Fatalf("Topic = %q, want syslog", got.Topic)
		}
		if got.Message != "plain payload after nils" {
			t.Fatalf("Message = %q, want %q", got.Message, "plain payload after nils")
		}
	})

	t.Run("rfc3164 double-space single-digit day", func(t *testing.T) {
		raw := "<134>Jan  5 08:09:10 edge-gw sshd[42]: Accepted publickey for admin"
		got, err := Parse([]byte(raw), ref, "192.0.2.3")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if got.Format != FormatRFC3164 {
			t.Fatalf("Format = %q, want %q", got.Format, FormatRFC3164)
		}
		wantTS := time.Date(2026, 1, 5, 8, 9, 10, 0, time.UTC)
		if !got.Timestamp.Equal(wantTS) {
			t.Fatalf("Timestamp = %v, want %v", got.Timestamp, wantTS)
		}
		if got.Hostname != "edge-gw" || got.AppName != "sshd" {
			t.Fatalf("host=%q app=%q, want edge-gw/sshd", got.Hostname, got.AppName)
		}
		if got.Topic != "sshd" {
			t.Fatalf("Topic = %q, want sshd", got.Topic)
		}
		if got.Severity != victorialogs.SeverityInfo {
			t.Fatalf("Severity = %q, want info", got.Severity)
		}
		if got.Message != "Accepted publickey for admin" {
			t.Fatalf("Message = %q", got.Message)
		}
	})

	t.Run("rfc3164 year boundary Dec 31 received on Jan 1", func(t *testing.T) {
		jan1 := time.Date(2027, 1, 1, 0, 1, 0, 0, time.UTC)
		raw := "<134>Dec 31 23:59:58 rtr-edge ntpd[9]: clock synced"
		got, err := Parse([]byte(raw), jan1, "192.0.2.4")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		wantTS := time.Date(2026, 12, 31, 23, 59, 58, 0, time.UTC)
		if !got.Timestamp.Equal(wantTS) {
			t.Fatalf("Timestamp = %v, want %v", got.Timestamp, wantTS)
		}
	})

	t.Run("rfc3164 year boundary Jan 1 received on Dec 31", func(t *testing.T) {
		dec31 := time.Date(2026, 12, 31, 23, 59, 58, 0, time.UTC)
		raw := "<134>Jan  1 00:00:05 rtr-edge ntpd[9]: happy new year"
		got, err := Parse([]byte(raw), dec31, "192.0.2.4")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		wantTS := time.Date(2027, 1, 1, 0, 0, 5, 0, time.UTC)
		if !got.Timestamp.Equal(wantTS) {
			t.Fatalf("Timestamp = %v, want %v", got.Timestamp, wantTS)
		}
	})

	t.Run("rfc3164 leap day Feb 29 received in following year", func(t *testing.T) {
		nextYear := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		raw := "<134>Feb 29 12:00:00 rtr-leap kernel: leap tick"
		got, err := Parse([]byte(raw), nextYear, "192.0.2.5")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		wantTS := time.Date(2024, 2, 29, 12, 0, 0, 0, time.UTC)
		if !got.Timestamp.Equal(wantTS) {
			t.Fatalf("Timestamp = %v, want %v", got.Timestamp, wantTS)
		}
	})

	t.Run("rfc3164 router clock 25h fast stays in current year", func(t *testing.T) {
		raw := "<134>Jun 16 11:00:00 rtr-fast ntpd[9]: forward drift"
		got, err := Parse([]byte(raw), ref, "192.0.2.5")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		wantTS := time.Date(2026, 6, 16, 11, 0, 0, 0, time.UTC)
		if !got.Timestamp.Equal(wantTS) {
			t.Fatalf("Timestamp = %v, want %v", got.Timestamp, wantTS)
		}
	})

	t.Run("routeros ISO-8601 with colon offset and fractional seconds", func(t *testing.T) {
		raw := "<134>2026-06-15T14:22:33.123456+02:00 rb5009 bgp,info: session established"
		got, err := Parse([]byte(raw), ref, "192.0.2.6")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if got.Format != FormatRouterOS {
			t.Fatalf("Format = %q, want %q", got.Format, FormatRouterOS)
		}
		wantTS := time.Date(2026, 6, 15, 12, 22, 33, 123456000, time.UTC)
		if !got.Timestamp.Equal(wantTS) {
			t.Fatalf("Timestamp = %v, want %v", got.Timestamp, wantTS)
		}
		if got.Hostname != "rb5009" || got.Topic != "bgp" || got.Severity != victorialogs.SeverityInfo {
			t.Fatalf("unexpected parsed fields: %+v", got)
		}
		if got.Message != "session established" {
			t.Fatalf("Message = %q", got.Message)
		}
	})

	t.Run("routeros ISO-8601 no-colon offset and variable fractional digits", func(t *testing.T) {
		cases := []struct {
			name   string
			raw    string
			wantTS time.Time
		}{
			{
				name:   "no fractional digits +0200",
				raw:    "<134>2026-06-15T14:22:33+0200 ccr2004 system,warning: high cpu",
				wantTS: time.Date(2026, 6, 15, 12, 22, 33, 0, time.UTC),
			},
			{
				name:   "1 fractional digit +0200",
				raw:    "<134>2026-06-15T14:22:33.5+0200 ccr2004 system,warning: high cpu",
				wantTS: time.Date(2026, 6, 15, 12, 22, 33, 500000000, time.UTC),
			},
			{
				name:   "9 fractional digits space-separated -0500",
				raw:    "2026-06-15 07:22:33.123456789-0500 interface,info: ether1 link up",
				wantTS: time.Date(2026, 6, 15, 12, 22, 33, 123456789, time.UTC),
			},
			{
				name:   "Z suffix 3 fractional digits",
				raw:    "2026-06-15T12:22:33.007Z firewall,debug: drop rule hit",
				wantTS: time.Date(2026, 6, 15, 12, 22, 33, 7000000, time.UTC),
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := Parse([]byte(tc.raw), ref, "192.0.2.7")
				if err != nil {
					t.Fatalf("Parse() error = %v", err)
				}
				if got.Format != FormatRouterOS {
					t.Fatalf("Format = %q, want %q", got.Format, FormatRouterOS)
				}
				if !got.Timestamp.Equal(tc.wantTS) {
					t.Fatalf("Timestamp = %v, want %v", got.Timestamp, tc.wantTS)
				}
			})
		}
	})

	t.Run("BSD without hostname", func(t *testing.T) {
		raw := "<132>Jan 15 10:20:30 kernel[123]: eth0 promiscuous mode"
		got, err := Parse([]byte(raw), ref, "192.0.2.8")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if got.Format != FormatRFC3164 {
			t.Fatalf("Format = %q, want %q", got.Format, FormatRFC3164)
		}
		if got.Hostname != "" {
			t.Fatalf("Hostname = %q, want empty", got.Hostname)
		}
		if got.AppName != "kernel" || got.Topic != "kernel" {
			t.Fatalf("AppName=%q Topic=%q, want kernel", got.AppName, got.Topic)
		}
		if got.Severity != victorialogs.SeverityWarning {
			t.Fatalf("Severity = %q, want warning", got.Severity)
		}
		if got.Message != "eth0 promiscuous mode" {
			t.Fatalf("Message = %q", got.Message)
		}
	})

	t.Run("routeros default format with no PRI timestamp or host", func(t *testing.T) {
		raw := "system,error,critical login failure for user admin from 198.51.100.7"
		got, err := Parse([]byte(raw), ref, "198.51.100.1")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if got.Format != FormatRouterOS {
			t.Fatalf("Format = %q, want %q", got.Format, FormatRouterOS)
		}
		if got.Facility != "unknown" {
			t.Fatalf("Facility = %q, want unknown", got.Facility)
		}
		if got.Hostname != "" {
			t.Fatalf("Hostname = %q, want empty", got.Hostname)
		}
		if !got.Timestamp.Equal(ref) {
			t.Fatalf("Timestamp = %v, want %v", got.Timestamp, ref)
		}
		if got.Severity != victorialogs.SeverityCritical {
			t.Fatalf("Severity = %q, want critical", got.Severity)
		}
		if got.Topic != "system" {
			t.Fatalf("Topic = %q, want system", got.Topic)
		}
		if strings.Join(got.Topics, ",") != "system,error,critical" {
			t.Fatalf("Topics = %v", got.Topics)
		}
		if got.Message != "login failure for user admin from 198.51.100.7" {
			t.Fatalf("Message = %q", got.Message)
		}
	})

	t.Run("raw fallback without PRI or structured header", func(t *testing.T) {
		raw := "unstructured device event happened"
		got, err := Parse([]byte(raw), ref, "192.0.2.9")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if got.Format != FormatRaw {
			t.Fatalf("Format = %q, want %q", got.Format, FormatRaw)
		}
		if got.Facility != "unknown" || got.Severity != victorialogs.SeverityInfo || got.Topic != "syslog" {
			t.Fatalf("unexpected metadata: %+v", got)
		}
		if got.Message != raw {
			t.Fatalf("Message = %q, want %q", got.Message, raw)
		}
	})
}

func TestParse_SeverityResolutionAndPRIFallback(t *testing.T) {
	ref := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	t.Run("unordered multi-topic picks highest severity", func(t *testing.T) {
		cases := []struct {
			raw       string
			wantSev   string
			wantTopic string
		}{
			{"system,error,critical boom", victorialogs.SeverityCritical, "system"},
			{"critical,system,info boom", victorialogs.SeverityCritical, "system"},
			{"debug,bgp,error,warning peer down", victorialogs.SeverityError, "bgp"},
			{"info,warning,pppoe flap", victorialogs.SeverityWarning, "pppoe"},
			{"error,critical: severity only", victorialogs.SeverityCritical, "critical"},
			{"SYSTEM,ERROR,SYSTEM duplicate case", victorialogs.SeverityError, "system"},
		}
		for _, tc := range cases {
			got, err := Parse([]byte(tc.raw), ref, "")
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tc.raw, err)
			}
			if got.Severity != tc.wantSev {
				t.Errorf("Parse(%q).Severity = %q, want %q", tc.raw, got.Severity, tc.wantSev)
			}
			if got.Topic != tc.wantTopic {
				t.Errorf("Parse(%q).Topic = %q, want %q", tc.raw, got.Topic, tc.wantTopic)
			}
		}
	})

	t.Run("PRI fallback when add-topics-string is disabled", func(t *testing.T) {
		cases := []struct {
			pri     string
			wantSev string
		}{
			{"<128>", victorialogs.SeverityCritical}, // emerg (0)
			{"<129>", victorialogs.SeverityCritical}, // alert (1)
			{"<130>", victorialogs.SeverityCritical}, // crit (2)
			{"<131>", victorialogs.SeverityError},    // err (3)
			{"<132>", victorialogs.SeverityWarning},  // warn (4)
			{"<133>", victorialogs.SeverityInfo},     // notice (5)
			{"<134>", victorialogs.SeverityInfo},     // info (6)
			{"<135>", victorialogs.SeverityDebug},    // debug (7)
		}
		for _, tc := range cases {
			raw := tc.pri + "Jan  5 08:09:10 rtr-1 login failure without topics"
			got, err := Parse([]byte(raw), ref, "")
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", raw, err)
			}
			if got.Severity != tc.wantSev {
				t.Errorf("PRI %s severity = %q, want %q", tc.pri, got.Severity, tc.wantSev)
			}
			if got.Topic != "syslog" {
				t.Errorf("PRI %s topic = %q, want syslog", tc.pri, got.Topic)
			}
		}
	})

	t.Run("topic without severity token falls back to PRI severity", func(t *testing.T) {
		got, err := Parse([]byte("<131>interface,bridge: ether2 disabled"), ref, "")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if got.Severity != victorialogs.SeverityError {
			t.Fatalf("Severity = %q, want error", got.Severity)
		}
		if got.Topic != "interface" {
			t.Fatalf("Topic = %q, want interface", got.Topic)
		}
	})
}

func TestParse_SanitizationAndLengthCap(t *testing.T) {
	ref := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	t.Run("invalid UTF-8 and embedded NUL bytes are sanitized", func(t *testing.T) {
		raw := append([]byte("system,info hello\x00world "), 0xff, 0xfe, '!', 0x00)
		got, err := Parse(raw, ref, "")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if !utf8.ValidString(got.Message) {
			t.Fatalf("Message is not valid UTF-8: %q", got.Message)
		}
		if strings.ContainsRune(got.Message, 0) {
			t.Fatalf("Message still contains NUL byte: %q", got.Message)
		}
		if !strings.Contains(got.Message, "\uFFFD") {
			t.Fatalf("expected replacement character in %q", got.Message)
		}
		if !strings.Contains(got.Message, "helloworld") {
			t.Fatalf("expected NUL stripped to join helloworld, got %q", got.Message)
		}
	})

	t.Run("16 KiB rune-safe truncation", func(t *testing.T) {
		// Build payload whose byte boundary at 16384 falls inside a 4-byte rune.
		prefix := "a"
		payload := prefix + strings.Repeat("🔥", MaxMessageBytes/4+100)
		got, err := Parse([]byte("system,info "+payload), ref, "")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if len(got.Message) > MaxMessageBytes {
			t.Fatalf("len(Message) = %d, want <= %d", len(got.Message), MaxMessageBytes)
		}
		if !utf8.ValidString(got.Message) {
			t.Fatalf("truncated Message is not valid UTF-8")
		}
		if len(got.Message) != MaxMessageBytes-3 {
			t.Fatalf("len(Message) = %d, want rune-safe boundary %d", len(got.Message), MaxMessageBytes-3)
		}
	})

	t.Run("empty and whitespace-only frames return ErrEmptyMessage", func(t *testing.T) {
		for _, raw := range [][]byte{
			nil,
			{},
			[]byte("\r\n\x00"),
			[]byte("   \t  \r\n"),
			[]byte("\x00\x00   \x00"),
		} {
			if _, err := Parse(raw, ref, ""); !errors.Is(err, ErrEmptyMessage) {
				t.Errorf("Parse(%q) error = %v, want ErrEmptyMessage", raw, err)
			}
		}
	})

	t.Run("hostname and app_name are capped with UTF-8 safety", func(t *testing.T) {
		// Multi-byte UTF-8 runes crossing both 255-byte and 64-byte boundaries.
		longHost := "a" + strings.Repeat("🔥", 80) // 321 bytes
		longApp := "b" + strings.Repeat("🔥", 20)  // 81 bytes
		raw := "<134>1 2026-06-15T12:00:00Z " + longHost + " " + longApp + " - - - payload"

		got, err := Parse([]byte(raw), ref, "")
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if len(got.Hostname) > maxHostnameBytes {
			t.Fatalf("len(Hostname) = %d, want <= %d", len(got.Hostname), maxHostnameBytes)
		}
		if !utf8.ValidString(got.Hostname) {
			t.Fatalf("Hostname is not valid UTF-8")
		}
		if len(got.AppName) > maxAppNameBytes {
			t.Fatalf("len(AppName) = %d, want <= %d", len(got.AppName), maxAppNameBytes)
		}
		if !utf8.ValidString(got.AppName) {
			t.Fatalf("AppName is not valid UTF-8")
		}
	})

	t.Run("routeros topic prefix rejects more than 16 comma-separated topics", func(t *testing.T) {
		var sixteen []string
		sixteen = append(sixteen, "system")
		for i := 1; i < maxTopicTokens; i++ {
			sixteen = append(sixteen, "t"+string(rune('a'+i-1)))
		}
		okRaw := strings.Join(sixteen, ",") + ": allowed"
		gotOK, err := Parse([]byte(okRaw), ref, "")
		if err != nil {
			t.Fatalf("Parse(16 topics) error = %v", err)
		}
		if gotOK.Format != FormatRouterOS || len(gotOK.Topics) != maxTopicTokens {
			t.Fatalf("16 topics: Format=%q len(Topics)=%d, want routeros/%d", gotOK.Format, len(gotOK.Topics), maxTopicTokens)
		}

		seventeen := append(sixteen, "extra")
		tooManyRaw := strings.Join(seventeen, ",") + ": rejected"
		gotTooMany, err := Parse([]byte(tooManyRaw), ref, "")
		if err != nil {
			t.Fatalf("Parse(17 topics) error = %v", err)
		}
		if gotTooMany.Format != FormatRaw || len(gotTooMany.Topics) != 0 {
			t.Fatalf("17 topics: Format=%q len(Topics)=%d, want raw/0", gotTooMany.Format, len(gotTooMany.Topics))
		}
	})
}
