package syslog

import (
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestIPLimiter_TokenRefillAndBurst(t *testing.T) {
	lim := NewIPLimiter(16)
	ip := netip.MustParseAddr("192.0.2.10")
	t0 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	// Burst of 3 succeeds immediately; 4th is rejected.
	for i := range 3 {
		if !lim.Allow(ip, t0, 2, 3) {
			t.Fatalf("request %d within burst unexpectedly denied", i+1)
		}
	}
	if lim.Allow(ip, t0, 2, 3) {
		t.Fatal("4th request at same instant should be denied")
	}

	// Clock moving backwards must not grant or break tokens.
	if lim.Allow(ip, t0.Add(-time.Second), 2, 3) {
		t.Fatal("request with earlier timestamp should remain denied")
	}

	// Half a second at 2 tokens/sec refills exactly 1 token.
	t1 := t0.Add(500 * time.Millisecond)
	if !lim.Allow(ip, t1, 2, 3) {
		t.Fatal("request after 1-token refill should be allowed")
	}
	if lim.Allow(ip, t1, 2, 3) {
		t.Fatal("second request immediately after 1-token refill should be denied")
	}

	// Long idle period caps bucket at burst (3), not elapsed*rate.
	t2 := t1.Add(30 * time.Second)
	for i := range 3 {
		if !lim.Allow(ip, t2, 2, 3) {
			t.Fatalf("post-idle burst request %d unexpectedly denied", i+1)
		}
	}
	if lim.Allow(ip, t2, 2, 3) {
		t.Fatal("4th request after idle cap should be denied")
	}

	// IPv4-mapped IPv6 shares the same unmapped bucket.
	mapped := netip.MustParseAddr("::ffff:192.0.2.10")
	if lim.Allow(mapped, t2, 2, 3) {
		t.Fatal("IPv4-mapped IPv6 should share exhausted IPv4 bucket")
	}
	if lim.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", lim.Len())
	}
}

func TestIPLimiter_UnlimitedAndInvalidInputs(t *testing.T) {
	lim := NewIPLimiter(0)
	if lim.maxEntries != MaxTrackedIPs {
		t.Fatalf("default maxEntries = %d, want %d", lim.maxEntries, MaxTrackedIPs)
	}

	ip := netip.MustParseAddr("198.51.100.1")
	now := time.Now()
	for i := range 50 {
		if !lim.Allow(ip, now, 0, 1) {
			t.Fatalf("rate=0 request %d unexpectedly denied", i+1)
		}
	}
	if lim.Len() != 0 {
		t.Fatalf("rate=0 should not track entries, Len() = %d", lim.Len())
	}

	if !lim.Allow(netip.Addr{}, now, 1, 1) {
		t.Fatal("invalid addr should fail open as allowed")
	}

	// burst <= 0 falls back to ratePerSec.
	if !lim.Allow(ip, now, 2, 0) || !lim.Allow(ip, now, 2, 0) {
		t.Fatal("expected burst fallback to ratePerSec=2")
	}
	if lim.Allow(ip, now, 2, 0) {
		t.Fatal("3rd request with burst fallback=2 should be denied")
	}
}

func TestIPLimiter_LRUEvictionUnderSpoofedIPFlood(t *testing.T) {
	const maxEntries = 64
	lim := NewIPLimiter(maxEntries)
	t0 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	hotIP := netip.MustParseAddr("203.0.113.1")
	// Exhaust hotIP bucket (burst=1).
	if !lim.Allow(hotIP, t0, 1, 1) {
		t.Fatal("initial hotIP request should pass")
	}
	if lim.Allow(hotIP, t0, 1, 1) {
		t.Fatal("hotIP should now be depleted")
	}

	// Flood spoofed IPs while periodically touching hotIP so it stays MRU.
	for i := range 2000 {
		if i%32 == 0 {
			if lim.Allow(hotIP, t0, 1, 1) {
				t.Fatalf("hotIP was unexpectedly evicted at iteration %d", i)
			}
		}
		spoof := netip.MustParseAddr(fmt.Sprintf("10.%d.%d.%d", (i>>16)&0xff, (i>>8)&0xff, i&0xff))
		lim.Allow(spoof, t0, 1, 1)
		if got := lim.Len(); got > maxEntries {
			t.Fatalf("Len() = %d exceeded maxEntries %d at iteration %d", got, maxEntries, i)
		}
	}

	if got := lim.Len(); got != maxEntries {
		t.Fatalf("Len() = %d, want %d", got, maxEntries)
	}
}

func TestIPLimiter_ConcurrentRaceSafety(t *testing.T) {
	lim := NewIPLimiter(128)
	base := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 250 {
				ip := netip.MustParseAddr(fmt.Sprintf("192.0.%d.%d", (id+i)%4, i%80))
				now := base.Add(time.Duration(i) * 10 * time.Millisecond)
				_ = lim.Allow(ip, now, 10, 5)
				if i%25 == 0 {
					if l := lim.Len(); l > 128 {
						t.Errorf("Len() = %d exceeded cap 128", l)
					}
				}
			}
		}(g)
	}
	wg.Wait()
	if got := lim.Len(); got > 128 {
		t.Fatalf("final Len() = %d exceeded cap 128", got)
	}
}
