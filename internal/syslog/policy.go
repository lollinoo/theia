package syslog

import (
	"fmt"
	"net/netip"
	"strings"
)

const (
	// UnknownIPPolicyDrop drops syslog messages from source IPs not matched to any known device.
	UnknownIPPolicyDrop = "drop"
	// UnknownIPPolicyAllowlist accepts unmatched source IPs only when contained in AllowedPrefixes.
	UnknownIPPolicyAllowlist = "allowlist"
	// MaxAllowedCIDRs caps the number of configured allowlist prefixes.
	MaxAllowedCIDRs = 64
)

// PolicySnapshot captures the live-reloadable ingestion policy evaluated per packet.
type PolicySnapshot struct {
	UnknownIPPolicy string         // "drop" (default) | "allowlist"
	AllowedPrefixes []netip.Prefix // pre-parsed CIDRs for allowlist mode
	RateLimitPerIP  int            // tokens/sec (<= 0 disables limit)
	RateBurstPerIP  int            // token bucket burst
}

// PolicyProvider returns the current PolicySnapshot without blocking the ingestion hot path.
type PolicyProvider func() PolicySnapshot

// ParseCIDRList parses a comma-separated list of IPv4/IPv6 CIDR prefixes.
func ParseCIDRList(raw string) ([]netip.Prefix, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}

	parts := strings.Split(trimmed, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		if len(prefixes) >= MaxAllowedCIDRs {
			return nil, fmt.Errorf("too many allowed CIDRs: maximum is %d", MaxAllowedCIDRs)
		}
		p, err := netip.ParsePrefix(token)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", token, err)
		}
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		prefixes = append(prefixes, p.Masked())
	}
	if len(prefixes) == 0 {
		return nil, nil
	}
	return prefixes, nil
}

// Allowed reports whether an unmatched source IP should be accepted under the policy.
// Defaults safely to false ("drop") for any policy value other than "allowlist".
func (p PolicySnapshot) Allowed(ip netip.Addr) bool {
	if !strings.EqualFold(strings.TrimSpace(p.UnknownIPPolicy), UnknownIPPolicyAllowlist) {
		return false
	}
	if !ip.IsValid() {
		return false
	}
	unmapped := ip.Unmap()
	for _, prefix := range p.AllowedPrefixes {
		if prefix.Contains(unmapped) {
			return true
		}
	}
	return false
}
