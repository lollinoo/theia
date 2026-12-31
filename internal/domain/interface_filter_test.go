package domain

// This file exercises dynamic interface filter defaults and IANA ifType mapping.

import (
	"regexp"
	"testing"
)

func TestDefaultDynamicInterfaceRegex(t *testing.T) {
	re, err := regexp.Compile(DefaultDynamicInterfaceRegex)
	if err != nil {
		t.Fatalf("regexp.Compile(DefaultDynamicInterfaceRegex) error = %v", err)
	}
	if DefaultMaxInterfaceSeries <= 0 || DefaultMaxInterfaceSeries > HardMaxInterfaceSeries {
		t.Fatalf("invalid series defaults: default=%d hard=%d", DefaultMaxInterfaceSeries, HardMaxInterfaceSeries)
	}

	dynamicCases := []string{
		"<pppoe-user1>",
		"<pppoe-user\n>",
		"PPPOE-out1",
		"pppoe-user\ninjected",
		"l2tp-branch",
		"pptp-client",
		"sstp-hq",
		"ovpn-remote",
	}
	for _, name := range dynamicCases {
		if !re.MatchString(name) {
			t.Errorf("DefaultDynamicInterfaceRegex.MatchString(%q) = false, want true", name)
		}
	}

	staticCases := []string{
		"ether1",
		"sfp-sfpplus1",
		"bridge1",
		"vlan100",
	}
	for _, name := range staticCases {
		if re.MatchString(name) {
			t.Errorf("DefaultDynamicInterfaceRegex.MatchString(%q) = true, want false", name)
		}
	}
}

func TestIANAIfTypeName(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{0, "unknown"},
		{-1, "unknown"},
		{6, "ethernetCsmacd"},
		{23, "ppp"},
		{24, "softwareLoopback"},
		{53, "propVirtual"},
		{71, "ieee80211"},
		{131, "tunnel"},
		{135, "l2vlan"},
		{161, "ieee8023adLag"},
		{209, "bridge"},
		{117, "117"},
	}
	for _, tc := range cases {
		if got := IANAIfTypeName(tc.code); got != tc.want {
			t.Errorf("IANAIfTypeName(%d) = %q, want %q", tc.code, got, tc.want)
		}
	}
}
