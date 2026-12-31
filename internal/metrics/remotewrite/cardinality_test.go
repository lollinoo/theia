package remotewrite

import (
	"slices"
	"strings"
	"testing"

	"github.com/lollinoo/theia/internal/domain"
)

func ptrStr(s string) *string { return &s }
func ptrInt(v int) *int       { return &v }

func TestResolveInterfacePolicy_Precedence(t *testing.T) {
	// Defaults only.
	eff := ResolveInterfacePolicy(InterfacePolicyOverride{}, InterfacePolicyOverride{}, InterfacePolicyOverride{})
	if eff.DynamicInterfacesEnabled {
		t.Fatal("default DynamicInterfacesEnabled = true, want false")
	}
	if eff.DynamicInterfaceRegex != domain.DefaultDynamicInterfaceRegex {
		t.Fatalf("default regex = %q, want %q", eff.DynamicInterfaceRegex, domain.DefaultDynamicInterfaceRegex)
	}
	if eff.MaxInterfaceSeries != domain.DefaultMaxInterfaceSeries {
		t.Fatalf("default maxSeries = %d, want %d", eff.MaxInterfaceSeries, domain.DefaultMaxInterfaceSeries)
	}

	// Global overrides defaults.
	global := InterfacePolicyOverride{
		DynamicInterfacesEnabled: ptrBool(true),
		DynamicInterfaceRegex:    ptrStr(`^dyn-`),
		MaxInterfaceSeries:       ptrInt(128),
	}
	eff = ResolveInterfacePolicy(InterfacePolicyOverride{}, InterfacePolicyOverride{}, global)
	if !eff.DynamicInterfacesEnabled || eff.DynamicInterfaceRegex != `^dyn-` || eff.MaxInterfaceSeries != 128 {
		t.Fatalf("global override failed: %+v", eff)
	}

	// Profile overrides global; nil/empty/zero inherit from global.
	profile := InterfacePolicyOverride{
		DynamicInterfacesEnabled: ptrBool(false),
		DynamicInterfaceRegex:    ptrStr("   "),
		MaxInterfaceSeries:       ptrInt(0),
	}
	eff = ResolveInterfacePolicy(InterfacePolicyOverride{}, profile, global)
	if eff.DynamicInterfacesEnabled || eff.DynamicInterfaceRegex != `^dyn-` || eff.MaxInterfaceSeries != 128 {
		t.Fatalf("profile override failed: %+v", eff)
	}

	// Device overrides profile and global.
	device := InterfacePolicyOverride{
		DynamicInterfacesEnabled: ptrBool(true),
		DynamicInterfaceRegex:    ptrStr(`^tun-`),
		MaxInterfaceSeries:       ptrInt(64),
	}
	eff = ResolveInterfacePolicy(device, profile, global)
	if !eff.DynamicInterfacesEnabled || eff.DynamicInterfaceRegex != `^tun-` || eff.MaxInterfaceSeries != 64 {
		t.Fatalf("device override failed: %+v", eff)
	}
}

func TestResolveInterfacePolicy_InvalidRegexAndHardCeiling(t *testing.T) {
	eff := ResolveInterfacePolicy(
		InterfacePolicyOverride{
			DynamicInterfaceRegex: ptrStr("[unclosed"),
			MaxInterfaceSeries:    ptrInt(domain.HardMaxInterfaceSeries + 5000),
		},
		InterfacePolicyOverride{},
		InterfacePolicyOverride{},
	)
	if eff.DynamicInterfaceRegex != domain.DefaultDynamicInterfaceRegex {
		t.Fatalf("invalid regex did not fall back: got %q", eff.DynamicInterfaceRegex)
	}
	if eff.CompiledRegex == nil || !eff.CompiledRegex.MatchString("<pppoe-0001>") {
		t.Fatal("fallback regex failed to match <pppoe-0001>")
	}
	if eff.MaxInterfaceSeries != domain.HardMaxInterfaceSeries {
		t.Fatalf("MaxInterfaceSeries = %d, want clamped %d", eff.MaxInterfaceSeries, domain.HardMaxInterfaceSeries)
	}
}

func TestFilterInterfaces_TwoTierOrderingPreventsDynamicEvictingPhysical(t *testing.T) {
	// ASCII '<' (60) sorts before 'e' (101) and 's' (115); two-tier ordering must keep physical first.
	input := []string{
		"<pppoe-0001>",
		"<pppoe-0002>",
		"<l2tp-user>",
		"sfp1",
		"ether2",
		"ether1",
		"sfp-sfpplus1",
	}
	id := func(s string) string { return s }

	// Cap smaller than static count: only physical/static interfaces admitted.
	policy := ResolveInterfacePolicy(
		InterfacePolicyOverride{
			DynamicInterfacesEnabled: ptrBool(true),
			MaxInterfaceSeries:       ptrInt(3),
		},
		InterfacePolicyOverride{},
		InterfacePolicyOverride{},
	)
	kept, droppedDyn, droppedCard := FilterInterfaces(input, id, policy)
	want := []string{"ether1", "ether2", "sfp-sfpplus1"}
	if !slices.Equal(kept, want) {
		t.Fatalf("kept = %v, want %v", kept, want)
	}
	if droppedDyn != 0 || droppedCard != 4 {
		t.Fatalf("drops = (dyn=%d, card=%d), want (0, 4)", droppedDyn, droppedCard)
	}

	// Cap allows all 4 static plus 1 dynamic (sorted ascending within dynamic tier).
	policy.MaxInterfaceSeries = 5
	kept, droppedDyn, droppedCard = FilterInterfaces(input, id, policy)
	want = []string{"ether1", "ether2", "sfp-sfpplus1", "sfp1", "<l2tp-user>"}
	if !slices.Equal(kept, want) {
		t.Fatalf("kept = %v, want %v", kept, want)
	}
	if droppedDyn != 0 || droppedCard != 2 {
		t.Fatalf("drops = (dyn=%d, card=%d), want (0, 2)", droppedDyn, droppedCard)
	}
}

func TestFilterInterfaces_DynamicDisabledVsEnabledAndEdgeCases(t *testing.T) {
	input := []string{
		"ether1",
		"<pppoe-0001>",
		"pppoe-out1",
		"l2tp-in1",
		"pptp-in1",
		"sstp-out1",
		"ovpn-client1",
		"ether2",
	}
	id := func(s string) string { return s }

	disabled := ResolveInterfacePolicy(InterfacePolicyOverride{}, InterfacePolicyOverride{}, InterfacePolicyOverride{})
	kept, droppedDyn, droppedCard := FilterInterfaces(input, id, disabled)
	if !slices.Equal(kept, []string{"ether1", "ether2"}) {
		t.Fatalf("disabled kept = %v, want [ether1 ether2]", kept)
	}
	if droppedDyn != 6 || droppedCard != 0 {
		t.Fatalf("disabled drops = (dyn=%d, card=%d), want (6, 0)", droppedDyn, droppedCard)
	}

	enabled := ResolveInterfacePolicy(
		InterfacePolicyOverride{DynamicInterfacesEnabled: ptrBool(true)},
		InterfacePolicyOverride{},
		InterfacePolicyOverride{},
	)
	kept, droppedDyn, droppedCard = FilterInterfaces(input, id, enabled)
	if len(kept) != len(input) || droppedDyn != 0 || droppedCard != 0 {
		t.Fatalf("enabled got (len=%d, dyn=%d, card=%d), want (%d, 0, 0)", len(kept), droppedDyn, droppedCard, len(input))
	}

	// Empty slice returns nil, 0, 0.
	if k, d, c := FilterInterfaces(nil, id, disabled); k != nil || d != 0 || c != 0 {
		t.Fatalf("empty got (%v, %d, %d), want (nil, 0, 0)", k, d, c)
	}

	// Zero-value policy with nil CompiledRegex and MaxInterfaceSeries=0 falls back safely.
	kept, droppedDyn, droppedCard = FilterInterfaces([]string{"ether1", "<pppoe-9>"}, id, EffectiveInterfacePolicy{})
	if !slices.Equal(kept, []string{"ether1"}) || droppedDyn != 1 || droppedCard != 0 {
		t.Fatalf("zero-value policy got (%v, %d, %d), want ([ether1], 1, 0)", kept, droppedDyn, droppedCard)
	}

	// Direct FilterInterfaces enforces HardMaxInterfaceSeries even when caller bypasses ResolveInterfacePolicy.
	many := make([]string, domain.HardMaxInterfaceSeries+10)
	for i := range many {
		many[i] = "eth" + string(rune('a'+(i%26)))
	}
	kept, _, droppedCard = FilterInterfaces(many, id, EffectiveInterfacePolicy{MaxInterfaceSeries: domain.HardMaxInterfaceSeries + 500})
	if len(kept) != domain.HardMaxInterfaceSeries || droppedCard != 10 {
		t.Fatalf("hard ceiling got (kept=%d, droppedCard=%d), want (%d, 10)", len(kept), droppedCard, domain.HardMaxInterfaceSeries)
	}
}

func TestResolveInterfacePolicy_OversizedRegexAndMultilineDynamicName(t *testing.T) {
	tooLong := "^" + strings.Repeat("a", 256) // 257 chars > 256 cap
	eff := ResolveInterfacePolicy(
		InterfacePolicyOverride{DynamicInterfaceRegex: ptrStr(tooLong)},
		InterfacePolicyOverride{},
		InterfacePolicyOverride{},
	)
	if eff.DynamicInterfaceRegex != domain.DefaultDynamicInterfaceRegex {
		t.Fatalf("oversized regex = %q, want fallback %q", eff.DynamicInterfaceRegex, domain.DefaultDynamicInterfaceRegex)
	}

	// Multiline dynamic interface name must still match dynamic regex and be dropped when disabled.
	kept, droppedDyn, droppedCard := FilterInterfaces(
		[]string{"ether1", "<pppoe-u1\n>", "<pppoe-u2\r\n>"},
		func(s string) string { return s },
		eff,
	)
	if !slices.Equal(kept, []string{"ether1"}) || droppedDyn != 2 || droppedCard != 0 {
		t.Fatalf("multiline filter got (kept=%v, dyn=%d, card=%d), want ([ether1], 2, 0)", kept, droppedDyn, droppedCard)
	}
}
