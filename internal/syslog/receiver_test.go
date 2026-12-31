package syslog

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/victorialogs"
)

type recordingSink struct {
	mu      sync.Mutex
	entries []victorialogs.LogEntry
	onPush  func([]victorialogs.LogEntry)
}

func (s *recordingSink) Enqueue(entries []victorialogs.LogEntry) {
	if s.onPush != nil {
		s.onPush(entries)
	}
	s.mu.Lock()
	s.entries = append(s.entries, entries...)
	s.mu.Unlock()
}

func (s *recordingSink) Snapshot() []victorialogs.LogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]victorialogs.LogEntry, len(s.entries))
	copy(out, s.entries)
	return out
}

type mapDeviceLookup struct {
	mu      sync.RWMutex
	devices map[string]DeviceMatch
}

func (m *mapDeviceLookup) LookupDeviceByIP(ip string) (DeviceMatch, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.devices[ip]
	return d, ok
}

func syslogMetric(t *testing.T, reg *observability.Registry, name string) float64 {
	t.Helper()
	for _, line := range strings.Split(string(reg.MarshalPrometheus()), "\n") {
		if strings.HasPrefix(line, name+" ") {
			parts := strings.Fields(line)
			if len(parts) != 2 {
				t.Fatalf("unexpected metric line %q", line)
			}
			v, err := strconv.ParseFloat(parts[1], 64)
			if err != nil {
				t.Fatalf("parse metric %q: %v", line, err)
			}
			return v
		}
	}
	return 0
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestReceiver_ValidationAndLifecycle(t *testing.T) {
	sink := &recordingSink{}
	if _, err := NewReceiver(Config{Sink: sink}); err == nil {
		t.Fatal("expected error when both UDPAddr and TCPAddr are empty")
	}
	if _, err := NewReceiver(Config{UDPAddr: "127.0.0.1:0"}); err == nil {
		t.Fatal("expected error when Sink is nil")
	}

	// Double Stop on unstarted receiver must be safe.
	unstarted, err := NewReceiver(Config{UDPAddr: "127.0.0.1:0", Sink: sink})
	if err != nil {
		t.Fatalf("NewReceiver() error = %v", err)
	}
	unstarted.Stop()
	unstarted.Stop()
	if err := unstarted.Start(); err == nil {
		t.Fatal("expected error starting already-stopped receiver")
	}
}

func TestReceiver_UDP_EnrichmentPolicyAndRateLimit(t *testing.T) {
	reg := observability.NewRegistry()
	sink := &recordingSink{}
	lookup := &mapDeviceLookup{
		devices: map[string]DeviceMatch{
			"127.0.0.1": {
				DeviceID: "dev-1111",
				Hostname: "core-rb5009",
				Vendor:   "mikrotik",
			},
		},
	}

	var allowUnknown atomic.Bool
	allowUnknown.Store(false)
	var rateLimit atomic.Int32
	rateLimit.Store(0)
	var matched atomic.Bool
	matched.Store(true)

	prefixes, err := ParseCIDRList("127.0.0.0/8")
	if err != nil {
		t.Fatalf("ParseCIDRList() error = %v", err)
	}

	rcv, err := NewReceiver(Config{
		UDPAddr:  "127.0.0.1:0",
		Workers:  2,
		Sink:     sink,
		Registry: reg,
		DeviceLookup: deviceLookupFunc(func(ip string) (DeviceMatch, bool) {
			if !matched.Load() {
				return DeviceMatch{}, false
			}
			return lookup.LookupDeviceByIP(ip)
		}),
		PolicyProvider: func() PolicySnapshot {
			pol := UnknownIPPolicyDrop
			if allowUnknown.Load() {
				pol = UnknownIPPolicyAllowlist
			}
			return PolicySnapshot{
				UnknownIPPolicy: pol,
				AllowedPrefixes: prefixes,
				RateLimitPerIP:  int(rateLimit.Load()),
				RateBurstPerIP:  int(rateLimit.Load()),
			}
		},
	})
	if err != nil {
		t.Fatalf("NewReceiver() error = %v", err)
	}
	if err := rcv.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer rcv.Stop()

	conn, err := net.Dial("udp", rcv.UDPAddr().String())
	if err != nil {
		t.Fatalf("udp dial error = %v", err)
	}
	defer conn.Close()

	// 1. Managed device enrichment.
	if _, err := conn.Write([]byte("<134>2026-06-15T12:00:00+02:00 raw-host system,error,critical: link flap")); err != nil {
		t.Fatalf("write error = %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { return len(sink.Snapshot()) == 1 }, "enriched UDP entry")
	got := sink.Snapshot()[0]
	if got.DeviceID != "dev-1111" || got.Vendor != "mikrotik" || got.Hostname != "core-rb5009" {
		t.Fatalf("unexpected device enrichment: %+v", got)
	}
	if got.SourceType != victorialogs.SourceTypeSyslog || got.Protocol != "udp" || got.Format != FormatRouterOS {
		t.Fatalf("unexpected metadata: %+v", got)
	}
	if got.Severity != victorialogs.SeverityCritical || got.Topic != "system" || got.Topics != "system,error,critical" {
		t.Fatalf("unexpected topic/severity: %+v", got)
	}

	// 2. Empty/whitespace packet increments parse_error drop counter.
	if _, err := conn.Write([]byte("   \r\n")); err != nil {
		t.Fatalf("write empty error = %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return syslogMetric(t, reg, `theia_syslog_messages_dropped_total{reason="parse_error"}`) == 1
	}, "parse_error drop metric")

	// 3. Unknown IP dropped under drop policy.
	matched.Store(false)
	allowUnknown.Store(false)
	if _, err := conn.Write([]byte("system,info should be dropped")); err != nil {
		t.Fatalf("write unknown-drop error = %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return syslogMetric(t, reg, `theia_syslog_messages_dropped_total{reason="unknown_ip"}`) == 1
	}, "unknown_ip drop metric")

	// 4. Unknown IP accepted under allowlist CIDR.
	allowUnknown.Store(true)
	if _, err := conn.Write([]byte("system,warning allowlisted packet")); err != nil {
		t.Fatalf("write allowlist error = %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { return len(sink.Snapshot()) == 2 }, "allowlisted UDP entry")
	got2 := sink.Snapshot()[1]
	if got2.DeviceID != "" || got2.Vendor != "unknown" || got2.Hostname != "127.0.0.1" {
		t.Fatalf("unexpected unmatched allowlisted entry: %+v", got2)
	}

	// 5. Per-IP rate limiting drops excess burst.
	rateLimit.Store(2)
	for i := range 6 {
		if _, err := conn.Write([]byte(fmt.Sprintf("system,info burst-%d", i))); err != nil {
			t.Fatalf("write burst error = %v", err)
		}
	}
	waitUntil(t, 2*time.Second, func() bool {
		return syslogMetric(t, reg, `theia_syslog_messages_dropped_total{reason="rate_limited"}`) >= 1
	}, "rate_limited drop metric")
}

func TestReceiver_TCP_FramingAndOversizedDrop(t *testing.T) {
	reg := observability.NewRegistry()
	sink := &recordingSink{}
	prefixes, _ := ParseCIDRList("127.0.0.0/8")

	const maxFrame = 256
	rcv, err := NewReceiver(Config{
		TCPAddr:       "127.0.0.1:0",
		Workers:       2,
		MaxFrameBytes: maxFrame,
		Sink:          sink,
		Registry:      reg,
		PolicyProvider: func() PolicySnapshot {
			return PolicySnapshot{
				UnknownIPPolicy: UnknownIPPolicyAllowlist,
				AllowedPrefixes: prefixes,
			}
		},
	})
	if err != nil {
		t.Fatalf("NewReceiver() error = %v", err)
	}
	if err := rcv.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer rcv.Stop()

	// Octet-counted RFC 5424 frame (with embedded newline) + LF-delimited ISO-8601 line
	// + oversized LF line + valid follow-up line.
	conn, err := net.Dial("tcp", rcv.TCPAddr().String())
	if err != nil {
		t.Fatalf("tcp dial error = %v", err)
	}
	defer conn.Close()

	rfc5424 := "<134>1 2026-06-15T12:00:00Z rtr-1 app - - - system,info octet-counted msg"
	isoLine := "2026-06-15T12:01:00+02:00 bgp,warning iso-line not octet count"
	oversizedLine := "system,info " + strings.Repeat("x", maxFrame+32)
	followUp := "system,info after oversized"

	wire := fmt.Sprintf("%d %s%s\n%s\n%s\n", len(rfc5424), rfc5424, isoLine, oversizedLine, followUp)
	if _, err := conn.Write([]byte(wire)); err != nil {
		t.Fatalf("tcp write error = %v", err)
	}

	waitUntil(t, 2*time.Second, func() bool { return len(sink.Snapshot()) == 3 }, "3 valid TCP frames")
	waitUntil(t, 2*time.Second, func() bool {
		return syslogMetric(t, reg, `theia_syslog_messages_dropped_total{reason="frame_too_large"}`) >= 1
	}, "frame_too_large drop for oversized LF line")

	got := sink.Snapshot()
	byMsg := make(map[string]victorialogs.LogEntry, len(got))
	for _, entry := range got {
		byMsg[entry.Message] = entry
	}
	f0, ok := byMsg["octet-counted msg"]
	if !ok || f0.Format != FormatRFC5424 || f0.Protocol != "tcp" {
		t.Fatalf("missing or invalid rfc5424 octet-counted tcp frame in %+v", got)
	}
	f1, ok := byMsg["iso-line not octet count"]
	if !ok || f1.Format != FormatRouterOS || f1.Protocol != "tcp" {
		t.Fatalf("missing or invalid ISO-8601 LF frame in %+v", got)
	}
	f2, ok := byMsg["after oversized"]
	if !ok || f2.Protocol != "tcp" {
		t.Fatalf("missing or invalid follow-up frame after oversized line in %+v", got)
	}

	// Oversized octet-counted header on a new connection drops cleanly without crashing.
	conn2, err := net.Dial("tcp", rcv.TCPAddr().String())
	if err != nil {
		t.Fatalf("tcp dial 2 error = %v", err)
	}
	defer conn2.Close()
	if _, err := fmt.Fprintf(conn2, "%d %s", maxFrame+10, strings.Repeat("z", maxFrame+10)); err != nil {
		t.Fatalf("tcp write oversized octet error = %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return syslogMetric(t, reg, `theia_syslog_messages_dropped_total{reason="frame_too_large"}`) >= 2
	}, "frame_too_large drop for oversized octet frame")
}

func TestReceiver_TCP_MaxConnectionsEnforced(t *testing.T) {
	reg := observability.NewRegistry()
	sink := &recordingSink{}

	rcv, err := NewReceiver(Config{
		TCPAddr:           "127.0.0.1:0",
		MaxTCPConnections: 2,
		Sink:              sink,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("NewReceiver() error = %v", err)
	}
	if err := rcv.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer rcv.Stop()

	addr := rcv.TCPAddr().String()
	c1, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial c1 error = %v", err)
	}
	defer c1.Close()
	c2, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial c2 error = %v", err)
	}
	defer c2.Close()

	// Wait until both slots are acquired by the accept loop.
	waitUntil(t, 2*time.Second, func() bool {
		rcv.mu.Lock()
		n := len(rcv.activeConns)
		rcv.mu.Unlock()
		return n == 2
	}, "2 active TCP connections")

	c3, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial c3 error = %v", err)
	}
	defer c3.Close()

	waitUntil(t, 2*time.Second, func() bool {
		return syslogMetric(t, reg, `theia_syslog_messages_dropped_total{reason="connection_limit"}`) == 1
	}, "connection_limit drop metric")
}

func TestReceiver_StopDrainsQueuedPackets(t *testing.T) {
	reg := observability.NewRegistry()
	prefixes, _ := ParseCIDRList("127.0.0.0/8")

	firstEntered := make(chan struct{})
	release := make(chan struct{})
	var firstOnce sync.Once
	sink := &recordingSink{
		onPush: func([]victorialogs.LogEntry) {
			firstOnce.Do(func() {
				close(firstEntered)
				<-release
			})
		},
	}

	rcv, err := NewReceiver(Config{
		TCPAddr:       "127.0.0.1:0",
		Workers:       1,
		QueueCapacity: 64,
		Sink:          sink,
		Registry:      reg,
		PolicyProvider: func() PolicySnapshot {
			return PolicySnapshot{
				UnknownIPPolicy: UnknownIPPolicyAllowlist,
				AllowedPrefixes: prefixes,
			}
		},
	})
	if err != nil {
		t.Fatalf("NewReceiver() error = %v", err)
	}
	if err := rcv.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	conn, err := net.Dial("tcp", rcv.TCPAddr().String())
	if err != nil {
		t.Fatalf("tcp dial error = %v", err)
	}

	const total = 25
	var b strings.Builder
	for i := range total {
		fmt.Fprintf(&b, "system,info queued-%d\n", i)
	}
	if _, err := conn.Write([]byte(b.String())); err != nil {
		t.Fatalf("tcp write error = %v", err)
	}
	_ = conn.Close()

	<-firstEntered
	waitUntil(t, 2*time.Second, func() bool {
		return syslogMetric(t, reg, `theia_syslog_packets_received_total{proto="tcp"}`) == total
	}, "all TCP packets queued before Stop")

	stopDone := make(chan struct{})
	go func() {
		rcv.Stop()
		close(stopDone)
	}()

	// Release worker after Stop has started closing listeners/channels.
	time.Sleep(20 * time.Millisecond)
	close(release)

	select {
	case <-stopDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop() did not finish draining in time")
	}

	if got := len(sink.Snapshot()); got != total {
		t.Fatalf("drained entries = %d, want %d", got, total)
	}
}

type deviceLookupFunc func(ip string) (DeviceMatch, bool)

func (f deviceLookupFunc) LookupDeviceByIP(ip string) (DeviceMatch, bool) {
	return f(ip)
}

func TestReceiver_TCP_EOFTerminatedISO8601FrameNotDropped(t *testing.T) {
	reg := observability.NewRegistry()
	sink := &recordingSink{}
	prefixes, _ := ParseCIDRList("127.0.0.0/8")

	rcv, err := NewReceiver(Config{
		TCPAddr:  "127.0.0.1:0",
		Workers:  1,
		Sink:     sink,
		Registry: reg,
		PolicyProvider: func() PolicySnapshot {
			return PolicySnapshot{
				UnknownIPPolicy: UnknownIPPolicyAllowlist,
				AllowedPrefixes: prefixes,
			}
		},
	})
	if err != nil {
		t.Fatalf("NewReceiver() error = %v", err)
	}
	if err := rcv.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer rcv.Stop()

	conn, err := net.Dial("tcp", rcv.TCPAddr().String())
	if err != nil {
		t.Fatalf("tcp dial error = %v", err)
	}
	// Send an ISO-8601 line starting with '2' without a trailing LF, then close immediately.
	if _, err := conn.Write([]byte("2026-06-15T12:00:00Z bgp,warning: eof-terminated iso frame")); err != nil {
		t.Fatalf("tcp write error = %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("tcp close error = %v", err)
	}

	waitUntil(t, 2*time.Second, func() bool { return len(sink.Snapshot()) == 1 }, "EOF-terminated ISO-8601 TCP frame")
	got := sink.Snapshot()[0]
	if got.Format != FormatRouterOS || got.Protocol != "tcp" {
		t.Fatalf("unexpected metadata: %+v", got)
	}
	if got.Message != "eof-terminated iso frame" {
		t.Fatalf("Message = %q, want %q", got.Message, "eof-terminated iso frame")
	}
}

func TestReceiver_UnknownIPDroppedBeforeRateLimiter(t *testing.T) {
	reg := observability.NewRegistry()
	sink := &recordingSink{}
	managedIP := netip.MustParseAddr("10.0.0.1")

	rcv, err := NewReceiver(Config{
		UDPAddr:       "127.0.0.1:0",
		MaxTrackedIPs: 2,
		Sink:          sink,
		Registry:      reg,
		DeviceLookup: &mapDeviceLookup{
			devices: map[string]DeviceMatch{
				managedIP.String(): {
					DeviceID: "dev-managed-1",
					Hostname: "edge-rtr-1",
					Vendor:   "mikrotik",
				},
			},
		},
		PolicyProvider: func() PolicySnapshot {
			return PolicySnapshot{
				UnknownIPPolicy: UnknownIPPolicyDrop,
				RateLimitPerIP:  1,
				RateBurstPerIP:  2,
			}
		},
	})
	if err != nil {
		t.Fatalf("NewReceiver() error = %v", err)
	}

	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	// Exhaust the managed router's burst of 2 tokens.
	for i := range 2 {
		rcv.processPacket(rawPacket{
			data:       []byte(fmt.Sprintf("system,info managed-%d", i)),
			sourceIP:   managedIP,
			receivedAt: now,
			proto:      protoUDP,
		})
	}
	if got := rcv.limiter.Len(); got != 1 {
		t.Fatalf("limiter.Len() = %d, want 1", got)
	}

	// Flood with distinct unknown IPs exceeding MaxTrackedIPs.
	const spoofCount = 10
	for i := 1; i <= spoofCount; i++ {
		rcv.processPacket(rawPacket{
			data:       []byte("system,info spoofed"),
			sourceIP:   netip.MustParseAddr(fmt.Sprintf("198.51.100.%d", i)),
			receivedAt: now,
			proto:      protoUDP,
		})
	}
	if got := rcv.limiter.Len(); got != 1 {
		t.Fatalf("limiter.Len() after unknown-IP flood = %d, want 1 (unknown IPs must not enter LRU)", got)
	}
	if got := syslogMetric(t, reg, `theia_syslog_messages_dropped_total{reason="unknown_ip"}`); got != spoofCount {
		t.Fatalf("unknown_ip drops = %v, want %d", got, spoofCount)
	}

	// Next packet from managed router at the same timestamp must still be rate-limited,
	// proving the flood did not evict its depleted token bucket.
	rcv.processPacket(rawPacket{
		data:       []byte("system,info managed-over-burst"),
		sourceIP:   managedIP,
		receivedAt: now,
		proto:      protoUDP,
	})
	if got := syslogMetric(t, reg, `theia_syslog_messages_dropped_total{reason="rate_limited"}`); got != 1 {
		t.Fatalf("rate_limited drops = %v, want 1", got)
	}
	if got := len(sink.Snapshot()); got != 2 {
		t.Fatalf("sink entries = %d, want 2", got)
	}
}
