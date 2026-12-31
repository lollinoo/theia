package syslog

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

func TestParseCIDRList(t *testing.T) {
	t.Run("empty and comma-only return nil", func(t *testing.T) {
		for _, raw := range []string{"", "   ", ", , "} {
			got, err := ParseCIDRList(raw)
			if err != nil {
				t.Fatalf("ParseCIDRList(%q) error = %v", raw, err)
			}
			if got != nil {
				t.Fatalf("ParseCIDRList(%q) = %v, want nil", raw, got)
			}
		}
	})

	t.Run("valid IPv4 IPv6 and mapped prefixes are masked", func(t *testing.T) {
		got, err := ParseCIDRList(" 192.0.2.5/24, 2001:db8::1/32, ::ffff:198.51.100.7/120 ")
		if err != nil {
			t.Fatalf("ParseCIDRList() error = %v", err)
		}
		if len(got) != 3 {
			t.Fatalf("len = %d, want 3", len(got))
		}
		want := []string{"192.0.2.0/24", "2001:db8::/32", "198.51.100.0/24"}
		for i, w := range want {
			if got[i].String() != w {
				t.Errorf("prefix[%d] = %q, want %q", i, got[i].String(), w)
			}
		}
	})

	t.Run("invalid CIDR returns error", func(t *testing.T) {
		for _, bad := range []string{"192.0.2.1", "999.0.0.0/24", "192.0.2.0/33", "not-a-cidr"} {
			if _, err := ParseCIDRList(bad); err == nil {
				t.Errorf("ParseCIDRList(%q) expected error, got nil", bad)
			}
		}
	})

	t.Run("max 64 CIDRs accepted and 65th rejected", func(t *testing.T) {
		cidrs := make([]string, MaxAllowedCIDRs)
		for i := range MaxAllowedCIDRs {
			cidrs[i] = fmt.Sprintf("10.%d.0.0/16", i)
		}
		got, err := ParseCIDRList(strings.Join(cidrs, ","))
		if err != nil {
			t.Fatalf("64 CIDRs error = %v", err)
		}
		if len(got) != MaxAllowedCIDRs {
			t.Fatalf("len = %d, want %d", len(got), MaxAllowedCIDRs)
		}

		cidrs = append(cidrs, "192.0.2.0/24")
		if _, err := ParseCIDRList(strings.Join(cidrs, ",")); err == nil {
			t.Fatal("expected error for 65 CIDRs")
		}
	})
}

func TestPolicySnapshot_Allowed(t *testing.T) {
	prefixes, err := ParseCIDRList("192.0.2.0/24, 2001:db8:abcd::/48")
	if err != nil {
		t.Fatalf("ParseCIDRList() error = %v", err)
	}

	dropPolicy := PolicySnapshot{
		UnknownIPPolicy: UnknownIPPolicyDrop,
		AllowedPrefixes: prefixes,
	}
	if dropPolicy.Allowed(netip.MustParseAddr("192.0.2.10")) {
		t.Fatal("drop policy must reject matching CIDR")
	}

	// Empty or unrecognized policy defaults safely to drop.
	for _, pol := range []string{"", "accept_all", "unknown"} {
		p := PolicySnapshot{UnknownIPPolicy: pol, AllowedPrefixes: prefixes}
		if p.Allowed(netip.MustParseAddr("192.0.2.10")) {
			t.Errorf("policy %q must default to drop", pol)
		}
	}

	allowPolicy := PolicySnapshot{
		UnknownIPPolicy: " AllowList ",
		AllowedPrefixes: prefixes,
	}
	cases := []struct {
		ip   netip.Addr
		want bool
	}{
		{netip.MustParseAddr("192.0.2.42"), true},
		{netip.MustParseAddr("::ffff:192.0.2.42"), true},
		{netip.MustParseAddr("2001:db8:abcd::99"), true},
		{netip.MustParseAddr("198.51.100.1"), false},
		{netip.MustParseAddr("2001:db8:ffff::1"), false},
		{netip.Addr{}, false},
	}
	for _, tc := range cases {
		if got := allowPolicy.Allowed(tc.ip); got != tc.want {
			t.Errorf("Allowed(%v) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}
