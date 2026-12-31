package domain

// This file defines dynamic interface filtering defaults and IANA ifType labels
// shared between SNMP collectors and the metrics emission pipeline.

import "strconv"

const (
	// DefaultDynamicInterfaceRegex matches ephemeral tunnel/subscriber interfaces
	// (e.g. MikroTik <pppoe-user>, l2tp-*, ovpn-*) excluded from metrics by default.
	// (?s) ensures embedded newlines cannot bypass the anchored pattern.
	DefaultDynamicInterfaceRegex = `(?is)^(<.*>|pppoe-.*|l2tp-.*|pptp-.*|sstp-.*|ovpn-.*)$`

	// DefaultMaxInterfaceSeries caps per-device emitted interface series when no
	// device or global override is set.
	DefaultMaxInterfaceSeries = 256

	// HardMaxInterfaceSeries is the upper cardinality ceiling enforced across all layers.
	HardMaxInterfaceSeries = 4096
)

// IANAIfTypeName maps an SNMP IANAifType integer to its canonical label string.
func IANAIfTypeName(ifType int) string {
	switch ifType {
	case 6:
		return "ethernetCsmacd"
	case 23:
		return "ppp"
	case 24:
		return "softwareLoopback"
	case 53:
		return "propVirtual"
	case 71:
		return "ieee80211"
	case 131:
		return "tunnel"
	case 135:
		return "l2vlan"
	case 161:
		return "ieee8023adLag"
	case 209:
		return "bridge"
	default:
		if ifType <= 0 {
			return "unknown"
		}
		return strconv.Itoa(ifType)
	}
}
