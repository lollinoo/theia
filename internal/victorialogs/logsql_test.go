package victorialogs

import (
	"strings"
	"testing"
)

func TestBuildFilterLogsQL_InjectionPrevention(t *testing.T) {
	evil := "foo\" \\ | delete \n line2 \r\t\x07\x00" + string([]byte{0xff, 0xfe})
	q, err := BuildFilterLogsQL(LogQueryFilter{
		SourceTypes:  []string{SourceTypeSyslog},
		Vendors:      []string{evil},
		Search:       evil,
		IncludeRegex: `err"\s+\| delete`,
		ExcludeRegex: `ok"\n\\`,
	})
	if err != nil {
		t.Fatalf("BuildFilterLogsQL() error = %v", err)
	}

	// Ensure no raw newline, CR, tab, NUL, or BEL escapes out of quotes.
	for _, forbidden := range []string{"\n", "\r", "\t", "\x00", "\x07"} {
		if strings.Contains(q, forbidden) {
			t.Fatalf("query contains raw control byte %q: %s", forbidden, q)
		}
	}
	if !strings.Contains(q, `\"`) || !strings.Contains(q, `\\`) || !strings.Contains(q, `\n`) || !strings.Contains(q, `\x07`) {
		t.Fatalf("expected escaped metacharacters in query: %s", q)
	}
	if !strings.Contains(q, "\uFFFD") {
		t.Fatalf("expected invalid UTF-8 replaced with U+FFFD in query: %s", q)
	}
	// Verify every literal pipe appears inside a quoted string, never as a LogsQL stage separator.
	inQuote := false
	escaped := false
	for i := 0; i < len(q); i++ {
		ch := q[i]
		if inQuote {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inQuote = false
			}
			continue
		}
		if ch == '"' {
			inQuote = true
			continue
		}
		if ch == '|' {
			t.Fatalf("unescaped pipe outside string literal at index %d: %s", i, q)
		}
	}
	if inQuote {
		t.Fatalf("unbalanced quote in LogsQL query: %s", q)
	}
}

func TestBuildFilterLogsQL_StrictAllowlistAndValidation(t *testing.T) {
	base := []string{SourceTypeSyslog}

	t.Run("bad source_type rejected", func(t *testing.T) {
		for _, bad := range [][]string{nil, {}, {"app"}, {"all"}, {"syslog | delete"}, {"*"}} {
			if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: bad}); err == nil {
				t.Errorf("SourceTypes=%v expected error", bad)
			}
		}
	})

	t.Run("bad severity rejected", func(t *testing.T) {
		for _, bad := range []string{"fatal", "warn", `error" OR *`, "emergency"} {
			if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, Severities: []string{bad}}); err == nil {
				t.Errorf("severity=%q expected error", bad)
			}
		}
	})

	t.Run("bad group_by and field rejected", func(t *testing.T) {
		for _, bad := range []string{"_msg", "source_ip", "topic | delete", "hostname"} {
			if _, err := allowlistedGroupBy(bad); err == nil {
				t.Errorf("group_by=%q expected error", bad)
			}
			if _, err := allowlistedField(bad); err == nil {
				t.Errorf("field=%q expected error", bad)
			}
		}
		if _, err := allowlistedField(""); err == nil {
			t.Error("empty field expected error")
		}
		if got, err := allowlistedGroupBy(""); err != nil || got != "topic" {
			t.Fatalf("empty group_by = (%q, %v), want (topic, nil)", got, err)
		}
	})

	t.Run("bad device_id topic source_ip and search rejected", func(t *testing.T) {
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, DeviceIDs: []string{"not-a-uuid"}}); err == nil {
			t.Error("expected error for invalid device_id")
		}
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, Topics: []string{"bgp | delete"}}); err == nil {
			t.Error("expected error for invalid topic")
		}
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, SourceIP: `192.0.2.1" | delete`}); err == nil {
			t.Error("expected error for invalid source_ip")
		}
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, Search: strings.Repeat("a", maxSearchRunes+1)}); err == nil {
			t.Error("expected error for oversized search")
		}
	})

	t.Run("regex >256 bytes and invalid syntax rejected", func(t *testing.T) {
		tooLong := strings.Repeat("a", maxRegexBytes+1)
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, IncludeRegex: tooLong}); err == nil {
			t.Error("expected error for include_regex >256 bytes")
		}
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, ExcludeRegex: tooLong}); err == nil {
			t.Error("expected error for exclude_regex >256 bytes")
		}
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, IncludeRegex: "[unclosed"}); err == nil {
			t.Error("expected error for invalid include_regex syntax")
		}
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, ExcludeRegex: "(abc"}); err == nil {
			t.Error("expected error for invalid exclude_regex syntax")
		}

		// Exact 256-byte boundary is accepted.
		exact := strings.Repeat("a", maxRegexBytes)
		if _, err := BuildFilterLogsQL(LogQueryFilter{SourceTypes: base, IncludeRegex: exact}); err != nil {
			t.Fatalf("256-byte regex unexpectedly rejected: %v", err)
		}
	})
}

func TestBuildFilterLogsQL_ExcludeOmittedSourceIPAndMultiTopic(t *testing.T) {
	t.Run("empty ExcludeRegex omitted completely", func(t *testing.T) {
		q, err := BuildFilterLogsQL(LogQueryFilter{
			SourceTypes:  []string{SourceTypeSyslog},
			ExcludeRegex: "   ",
		})
		if err != nil {
			t.Fatalf("BuildFilterLogsQL() error = %v", err)
		}
		if strings.Contains(q, "NOT _msg") {
			t.Fatalf("empty ExcludeRegex should be omitted, got: %s", q)
		}
		if q != `source_type:="syslog"` {
			t.Fatalf("query = %q, want %q", q, `source_type:="syslog"`)
		}
	})

	t.Run("valid SourceIP unmaps IPv4-mapped IPv6", func(t *testing.T) {
		q, err := BuildFilterLogsQL(LogQueryFilter{
			SourceTypes: []string{SourceTypeSyslog},
			SourceIP:    "::ffff:192.0.2.55",
		})
		if err != nil {
			t.Fatalf("BuildFilterLogsQL() error = %v", err)
		}
		if !strings.Contains(q, `source_ip:="192.0.2.55"`) {
			t.Fatalf("expected unmapped source_ip clause, got: %s", q)
		}
	})

	t.Run("multi-topic matching escapes regex metacharacters", func(t *testing.T) {
		q, err := BuildFilterLogsQL(LogQueryFilter{
			SourceTypes: []string{SourceTypeSyslog, SourceTypeTheiaBackend},
			DeviceIDs:   []string{"11111111-2222-3333-4444-555555555555"},
			Topics:      []string{"bgp.v4", "system", "bgp.v4"},
		})
		if err != nil {
			t.Fatalf("BuildFilterLogsQL() error = %v", err)
		}
		wantTopicClause := `(topic:in("bgp.v4","system") OR topics:~"(?:^|,)(?:bgp\\.v4|system)(?:,|$)")`
		if !strings.Contains(q, wantTopicClause) {
			t.Fatalf("query %s missing expected topic clause %s", q, wantTopicClause)
		}
		if !strings.Contains(q, `source_type:in("syslog","theia_backend")`) {
			t.Fatalf("missing source_type:in clause in %s", q)
		}
	})
}

func TestBuildQueryAndStatsLogsQL(t *testing.T) {
	filter := LogQueryFilter{SourceTypes: []string{SourceTypeSyslog}}

	q, err := BuildQueryLogsQL(filter, 50, "")
	if err != nil {
		t.Fatalf("BuildQueryLogsQL() error = %v", err)
	}
	if q != `source_type:="syslog" | sort by (_time desc) limit 51` {
		t.Fatalf("BuildQueryLogsQL() = %q", q)
	}
	if _, err := BuildQueryLogsQL(filter, 10, "sideways"); err == nil {
		t.Fatal("expected error for invalid direction")
	}

	top, err := BuildTopStatsLogsQL(filter, "topic", 0)
	if err != nil {
		t.Fatalf("BuildTopStatsLogsQL() error = %v", err)
	}
	if top != `source_type:="syslog" | stats by (topic) count() as count | sort by (count desc) | limit 10` {
		t.Fatalf("BuildTopStatsLogsQL() = %q", top)
	}
	if _, err := BuildTopStatsLogsQL(filter, "bad_field", 10); err == nil {
		t.Fatal("expected error for non-allowlisted top stats field")
	}

	sev, err := BuildSeverityStatsLogsQL(filter)
	if err != nil {
		t.Fatalf("BuildSeverityStatsLogsQL() error = %v", err)
	}
	if sev != `source_type:="syslog" | stats by (severity) count() as count` {
		t.Fatalf("BuildSeverityStatsLogsQL() = %q", sev)
	}
}
