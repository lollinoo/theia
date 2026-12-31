package syslog

import (
	"container/list"
	"net/netip"
	"sync"
	"time"
)

// MaxTrackedIPs bounds the per-IP LRU table so spoofed source-IP floods cannot exhaust memory.
const MaxTrackedIPs = 10000

type ipBucket struct {
	ip     netip.Addr
	tokens float64
	last   time.Time
}

// IPLimiter enforces a per-source-IP token bucket backed by a bounded O(1) LRU cache.
type IPLimiter struct {
	mu         sync.Mutex
	maxEntries int
	lru        *list.List
	entries    map[netip.Addr]*list.Element
}

// NewIPLimiter creates a bounded LRU per-IP token-bucket rate limiter.
// When maxEntries <= 0, MaxTrackedIPs is used.
func NewIPLimiter(maxEntries int) *IPLimiter {
	if maxEntries <= 0 {
		maxEntries = MaxTrackedIPs
	}
	return &IPLimiter{
		maxEntries: maxEntries,
		lru:        list.New(),
		entries:    make(map[netip.Addr]*list.Element),
	}
}

// Allow consumes one token for ip at timestamp now using the supplied ratePerSec and burst.
// When ratePerSec <= 0, rate limiting is disabled and Allow always returns true.
func (l *IPLimiter) Allow(ip netip.Addr, now time.Time, ratePerSec, burst int) bool {
	if ratePerSec <= 0 {
		return true
	}
	if burst <= 0 {
		burst = ratePerSec
	}
	if !ip.IsValid() {
		return true
	}
	ip = ip.Unmap()

	l.mu.Lock()
	defer l.mu.Unlock()

	maxTokens := float64(burst)
	if elem, ok := l.entries[ip]; ok {
		l.lru.MoveToFront(elem)
		b := elem.Value.(*ipBucket)
		if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
			b.tokens += elapsed * float64(ratePerSec)
			b.last = now
		}
		if b.tokens > maxTokens {
			b.tokens = maxTokens
		}
		if b.tokens < 1.0 {
			return false
		}
		b.tokens -= 1.0
		return true
	}

	if l.lru.Len() >= l.maxEntries {
		if tail := l.lru.Back(); tail != nil {
			l.lru.Remove(tail)
			delete(l.entries, tail.Value.(*ipBucket).ip)
		}
	}

	elem := l.lru.PushFront(&ipBucket{
		ip:     ip,
		tokens: maxTokens - 1.0,
		last:   now,
	})
	l.entries[ip] = elem
	return true
}

// Len returns the number of currently tracked source IPs.
func (l *IPLimiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lru.Len()
}
