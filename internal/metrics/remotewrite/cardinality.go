package remotewrite

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/lollinoo/theia/internal/domain"
)

const (
	DefaultDynamicInterfacesEnabled = false
	maxRegexCacheEntries            = 256
	maxDynamicInterfaceRegexLen     = 256
)

var (
	defaultDynamicRegex = regexp.MustCompile(domain.DefaultDynamicInterfaceRegex)

	regexCacheMu sync.RWMutex
	regexCache   = map[string]*regexp.Regexp{
		domain.DefaultDynamicInterfaceRegex: defaultDynamicRegex,
	}
)

// InterfacePolicyOverride represents an optional policy layer (device, profile, or global).
// Nil or zero/empty fields inherit from the next lower-precedence layer.
type InterfacePolicyOverride struct {
	DynamicInterfacesEnabled *bool
	DynamicInterfaceRegex    *string
	MaxInterfaceSeries       *int
}

// EffectiveInterfacePolicy is the resolved, validated interface filtering policy.
type EffectiveInterfacePolicy struct {
	DynamicInterfacesEnabled bool
	DynamicInterfaceRegex    string
	MaxInterfaceSeries       int
	CompiledRegex            *regexp.Regexp
}

// ResolveInterfacePolicy resolves precedence: device -> profile -> global -> defaults,
// clamps MaxInterfaceSeries to [1, domain.HardMaxInterfaceSeries], and compiles
// the regex via a bounded cache with safe fallback to domain.DefaultDynamicInterfaceRegex.
func ResolveInterfacePolicy(device, profile, global InterfacePolicyOverride) EffectiveInterfacePolicy {
	enabled := DefaultDynamicInterfacesEnabled
	pattern := domain.DefaultDynamicInterfaceRegex
	maxSeries := domain.DefaultMaxInterfaceSeries

	for _, layer := range []InterfacePolicyOverride{global, profile, device} {
		if layer.DynamicInterfacesEnabled != nil {
			enabled = *layer.DynamicInterfacesEnabled
		}
		if layer.DynamicInterfaceRegex != nil {
			if trimmed := strings.TrimSpace(*layer.DynamicInterfaceRegex); trimmed != "" {
				pattern = trimmed
			}
		}
		if layer.MaxInterfaceSeries != nil && *layer.MaxInterfaceSeries > 0 {
			maxSeries = *layer.MaxInterfaceSeries
		}
	}

	if maxSeries <= 0 {
		maxSeries = domain.DefaultMaxInterfaceSeries
	}
	if maxSeries > domain.HardMaxInterfaceSeries {
		maxSeries = domain.HardMaxInterfaceSeries
	}

	compiled, effectivePattern := compileCachedRegex(pattern)
	return EffectiveInterfacePolicy{
		DynamicInterfacesEnabled: enabled,
		DynamicInterfaceRegex:    effectivePattern,
		MaxInterfaceSeries:       maxSeries,
		CompiledRegex:            compiled,
	}
}

// FilterInterfaces applies two-tier deterministic admission so static/physical
// interfaces (sorted ascending) are always admitted before dynamic interfaces
// (sorted ascending when enabled), preventing ASCII '<' in <pppoe-*> from
// evicting physical uplinks under MaxInterfaceSeries.
func FilterInterfaces[T any](
	items []T,
	nameFn func(T) string,
	policy EffectiveInterfacePolicy,
) (kept []T, droppedDynamic int, droppedCardinality int) {
	if len(items) == 0 {
		return nil, 0, 0
	}

	re := policy.CompiledRegex
	if re == nil {
		re, _ = compileCachedRegex(policy.DynamicInterfaceRegex)
	}
	maxSeries := policy.MaxInterfaceSeries
	if maxSeries <= 0 {
		maxSeries = domain.DefaultMaxInterfaceSeries
	}
	if maxSeries > domain.HardMaxInterfaceSeries {
		maxSeries = domain.HardMaxInterfaceSeries
	}

	type namedItem struct {
		name string
		item T
	}

	staticItems := make([]namedItem, 0, len(items))
	dynamicItems := make([]namedItem, 0)
	for _, item := range items {
		name := sanitizeInterfaceName(nameFn(item))
		if re.MatchString(name) {
			dynamicItems = append(dynamicItems, namedItem{name: name, item: item})
		} else {
			staticItems = append(staticItems, namedItem{name: name, item: item})
		}
	}

	sortNamed := func(a, b namedItem) int {
		return cmp.Compare(a.name, b.name)
	}
	slices.SortStableFunc(staticItems, sortNamed)

	if !policy.DynamicInterfacesEnabled {
		droppedDynamic = len(dynamicItems)
		dynamicItems = nil
	} else {
		slices.SortStableFunc(dynamicItems, sortNamed)
	}

	kept = make([]T, 0, min(len(staticItems)+len(dynamicItems), maxSeries))
	for _, ni := range staticItems {
		if len(kept) < maxSeries {
			kept = append(kept, ni.item)
		} else {
			droppedCardinality++
		}
	}
	for _, ni := range dynamicItems {
		if len(kept) < maxSeries {
			kept = append(kept, ni.item)
		} else {
			droppedCardinality++
		}
	}
	return kept, droppedDynamic, droppedCardinality
}

func compileCachedRegex(pattern string) (*regexp.Regexp, string) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || len(pattern) > maxDynamicInterfaceRegexLen {
		return defaultDynamicRegex, domain.DefaultDynamicInterfaceRegex
	}

	regexCacheMu.RLock()
	if re, ok := regexCache[pattern]; ok {
		regexCacheMu.RUnlock()
		return re, pattern
	}
	regexCacheMu.RUnlock()

	re, err := regexp.Compile(pattern)
	if err != nil {
		return defaultDynamicRegex, domain.DefaultDynamicInterfaceRegex
	}

	regexCacheMu.Lock()
	if len(regexCache) >= maxRegexCacheEntries {
		clear(regexCache)
		regexCache[domain.DefaultDynamicInterfaceRegex] = defaultDynamicRegex
	}
	regexCache[pattern] = re
	regexCacheMu.Unlock()

	return re, pattern
}
