package syslog

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/victorialogs"
)

func TestWISPSyslogSimulator_DeterministicRouterOSFrames(t *testing.T) {
	pythonBin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}

	simPath := filepath.Join("..", "..", "docker", "wisp-lab", "syslog_sim.py")
	fixedTimeStr := "2026-01-02T03:04:05Z"
	fixedTime, err := time.Parse(time.RFC3339, fixedTimeStr)
	if err != nil {
		t.Fatalf("parse fixed time: %v", err)
	}

	runSim := func(router string) []byte {
		t.Helper()
		cmd := exec.Command(
			pythonBin,
			simPath,
			"--once",
			"--router", router,
			"--stdout",
			"--fixed-time", fixedTimeStr,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("syslog_sim.py failed for %s: %v\noutput:\n%s", router, err, string(out))
		}
		return out
	}

	// Running twice with the same router and fixed timestamp must be byte-for-byte identical.
	run1 := runSim("wisp-core-01")
	run2 := runSim("wisp-core-01")
	if !bytes.Equal(run1, run2) {
		t.Fatalf("expected byte-for-byte deterministic output:\nrun1:\n%s\nrun2:\n%s", string(run1), string(run2))
	}

	validSeverities := map[string]struct{}{
		victorialogs.SeverityCritical: {},
		victorialogs.SeverityError:    {},
		victorialogs.SeverityWarning:  {},
		victorialogs.SeverityInfo:     {},
		victorialogs.SeverityDebug:    {},
	}
	expectedTopics := []string{
		"system", "interface", "ospf", "bgp",
		"firewall", "account", "health", "pppoe",
	}

	assertParsedBatch := func(router, srcIP string, raw []byte) []ParsedMessage {
		t.Helper()
		rawLines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(rawLines) != len(expectedTopics) {
			t.Fatalf("router %s: expected %d lines in --once batch, got %d:\n%s", router, len(expectedTopics), len(rawLines), string(raw))
		}

		seenTopics := make(map[string]bool, len(expectedTopics))
		parsedAll := make([]ParsedMessage, 0, len(rawLines))
		for idx, line := range rawLines {
			line = strings.TrimSpace(line)
			if line == "" {
				t.Fatalf("router %s: unexpected empty line at index %d", router, idx)
			}
			parsed, err := Parse([]byte(line), fixedTime, srcIP)
			if err != nil {
				t.Fatalf("router %s: Parse(%q) failed: %v", router, line, err)
			}
			wantTS := fixedTime.Add(time.Duration(idx) * time.Second)
			if !parsed.Timestamp.Equal(wantTS) {
				t.Errorf("router %s: line %d timestamp = %s, want %s (raw: %q)", router, idx, parsed.Timestamp.Format(time.RFC3339), wantTS.Format(time.RFC3339), line)
			}
			if parsed.Hostname != router {
				t.Errorf("router %s: line %d hostname = %q, want %q", router, idx, parsed.Hostname, router)
			}
			if _, ok := validSeverities[parsed.Severity]; !ok {
				t.Errorf("router %s: line %d invalid severity %q", router, idx, parsed.Severity)
			}
			if parsed.Topic == "" || parsed.Topic == defaultTopic {
				t.Errorf("router %s: line %d unexpected fallback topic %q (raw: %q)", router, idx, parsed.Topic, line)
			}
			if strings.TrimSpace(parsed.Message) == "" {
				t.Errorf("router %s: line %d empty message (raw: %q)", router, idx, line)
			}
			if parsed.Format != FormatRouterOS {
				t.Errorf("router %s: line %d format = %q, want %q", router, idx, parsed.Format, FormatRouterOS)
			}
			seenTopics[parsed.Topic] = true
			parsedAll = append(parsedAll, parsed)
		}

		for _, topic := range expectedTopics {
			if !seenTopics[topic] {
				t.Errorf("router %s: missing expected topic %q in --once batch", router, topic)
			}
		}
		return parsedAll
	}

	assertParsedBatch("wisp-core-01", "172.31.250.21", run1)

	edgeOut := runSim("wisp-ix-edge-01")
	edgeParsed := assertParsedBatch("wisp-ix-edge-01", "172.31.250.25", edgeOut)

	foundBGPNeighbor := false
	for _, msg := range edgeParsed {
		if msg.Topic == "bgp" && strings.Contains(msg.Message, "203.0.113.11") && strings.Contains(msg.Message, "AS64512") {
			foundBGPNeighbor = true
			break
		}
	}
	if !foundBGPNeighbor {
		t.Errorf("expected wisp-ix-edge-01 bgp log to reference real topology neighbor 203.0.113.11 (AS64512); got:\n%s", string(edgeOut))
	}
}

func TestWISPSyslogSimulator_CyclesInterfaceLinkStateAndInterfaces(t *testing.T) {
	pythonBin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}

	simPath := filepath.Join("..", "..", "docker", "wisp-lab", "syslog_sim.py")
	fixedTimeStr := "2026-01-02T03:04:05Z"
	fixedTime, err := time.Parse(time.RFC3339, fixedTimeStr)
	if err != nil {
		t.Fatalf("parse fixed time: %v", err)
	}

	cmd := exec.Command(
		pythonBin,
		simPath,
		"--count", "16",
		"--router", "wisp-dc-agg-01",
		"--stdout",
		"--fixed-time", fixedTimeStr,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("syslog_sim.py --count 16 failed: %v\noutput:\n%s", err, string(out))
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 16 {
		t.Fatalf("expected 16 lines, got %d:\n%s", len(lines), string(out))
	}

	var (
		sawLinkDown bool
		sawLinkUp   bool
		sawEther1   bool
		sawEther2   bool
	)
	for idx, line := range lines {
		parsed, err := Parse([]byte(strings.TrimSpace(line)), fixedTime, "172.31.250.30")
		if err != nil {
			t.Fatalf("line %d Parse(%q) failed: %v", idx, line, err)
		}
		wantTS := fixedTime.Add(time.Duration(idx) * time.Second)
		if !parsed.Timestamp.Equal(wantTS) {
			t.Errorf("line %d timestamp = %s, want %s (raw: %q)", idx, parsed.Timestamp.Format(time.RFC3339), wantTS.Format(time.RFC3339), line)
		}
		if parsed.Topic != "interface" {
			continue
		}
		if parsed.Severity == victorialogs.SeverityWarning && strings.Contains(parsed.Message, "link down") {
			sawLinkDown = true
		}
		if parsed.Severity == victorialogs.SeverityInfo && strings.Contains(parsed.Message, "link up") {
			sawLinkUp = true
		}
		if strings.Contains(parsed.Message, "ether1") {
			sawEther1 = true
		}
		if strings.Contains(parsed.Message, "ether2") {
			sawEther2 = true
		}
	}

	if !sawLinkDown {
		t.Errorf("expected interface,warning (link down) event in 16-frame run; output:\n%s", string(out))
	}
	if !sawLinkUp {
		t.Errorf("expected interface,info (link up) event in 16-frame run; output:\n%s", string(out))
	}
	if !sawEther1 || !sawEther2 {
		t.Errorf("expected wisp-dc-agg-01 interface events to cover both ether1 and ether2 (ether1=%v ether2=%v); output:\n%s", sawEther1, sawEther2, string(out))
	}
}
