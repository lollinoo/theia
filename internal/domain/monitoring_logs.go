package domain

// This file defines monitoring log explorer and syslog runtime settings domain contracts.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

const (
	SyslogUnknownIPPolicyDrop      = "drop"
	SyslogUnknownIPPolicyAllowlist = "allowlist"

	SyslogMaxAllowedCIDRs       = 64
	SyslogMaxRateLimitPerIP     = 100000
	SyslogMaxRateBurstPerIP     = 200000
	DefaultSyslogRateLimitPerIP = 200
	DefaultSyslogRateBurstPerIP = 500
)

// ErrSavedLogQueryNotFound indicates that a saved log query does not exist.
var ErrSavedLogQueryNotFound = errors.New("saved log query not found")

// SavedLogQuery represents a persisted Log Explorer filter preset.
type SavedLogQuery struct {
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	Description       string          `json:"description"`
	FiltersJSON       json.RawMessage `json:"filters"`
	CreatedBy         *string         `json:"created_by"`
	CreatedByUsername string          `json:"created_by_username,omitempty"`
	IsShared          bool            `json:"is_shared"`
	CanEdit           bool            `json:"can_edit"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

// SavedLogQueryRepository persists Log Explorer saved queries.
type SavedLogQueryRepository interface {
	ListVisible(ctx context.Context, userID string) ([]SavedLogQuery, error)
	GetByID(ctx context.Context, id string) (*SavedLogQuery, error)
	CountPersonalByUser(ctx context.Context, userID string) (int, error)
	Create(ctx context.Context, query *SavedLogQuery) error
	Update(ctx context.Context, query *SavedLogQuery) error
	Delete(ctx context.Context, id string) error
}

// SyslogRuntimeSettings holds live-reloadable syslog receiver and backend app-log settings.
type SyslogRuntimeSettings struct {
	UnknownIPPolicy string   `json:"unknown_ip_policy"`
	AllowedCIDRs    []string `json:"allowed_cidrs"`
	RateLimitPerIP  int      `json:"rate_limit_per_ip"`
	RateBurstPerIP  int      `json:"rate_burst_per_ip"`
	AppLogsEnabled  bool     `json:"app_logs_enabled"`
}

// DefaultSyslogRuntimeSettings returns the default runtime syslog policy.
func DefaultSyslogRuntimeSettings() SyslogRuntimeSettings {
	return SyslogRuntimeSettings{
		UnknownIPPolicy: SyslogUnknownIPPolicyDrop,
		AllowedCIDRs:    []string{},
		RateLimitPerIP:  DefaultSyslogRateLimitPerIP,
		RateBurstPerIP:  DefaultSyslogRateBurstPerIP,
		AppLogsEnabled:  false,
	}
}

// NormalizeSyslogUnknownIPPolicy validates and canonicalizes an unknown-IP policy value.
func NormalizeSyslogUnknownIPPolicy(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SyslogUnknownIPPolicyDrop:
		return SyslogUnknownIPPolicyDrop, nil
	case SyslogUnknownIPPolicyAllowlist:
		return SyslogUnknownIPPolicyAllowlist, nil
	default:
		return "", fmt.Errorf("unknown_ip_policy must be %q or %q", SyslogUnknownIPPolicyDrop, SyslogUnknownIPPolicyAllowlist)
	}
}

// ParseAndNormalizeSyslogCIDRs validates up to SyslogMaxAllowedCIDRs CIDR prefixes and returns
// deduplicated canonical strings alongside parsed netip.Prefix values.
func ParseAndNormalizeSyslogCIDRs(raw []string) ([]string, []netip.Prefix, error) {
	seen := make(map[netip.Prefix]struct{}, len(raw))
	normalized := make([]string, 0, len(raw))
	prefixes := make([]netip.Prefix, 0, len(raw))

	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(trimmed)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid CIDR %q: %w", trimmed, err)
		}
		masked := prefix.Masked()
		if _, exists := seen[masked]; exists {
			continue
		}
		if len(prefixes) >= SyslogMaxAllowedCIDRs {
			return nil, nil, fmt.Errorf("allowed_cidrs cannot exceed %d entries", SyslogMaxAllowedCIDRs)
		}
		seen[masked] = struct{}{}
		prefixes = append(prefixes, masked)
		normalized = append(normalized, masked.String())
	}
	return normalized, prefixes, nil
}

// ParseSyslogAllowedCIDRsCSV parses a comma-separated CIDR allowlist string.
func ParseSyslogAllowedCIDRsCSV(csv string) ([]string, []netip.Prefix, error) {
	if strings.TrimSpace(csv) == "" {
		return []string{}, nil, nil
	}
	return ParseAndNormalizeSyslogCIDRs(strings.Split(csv, ","))
}

// FormatSyslogAllowedCIDRsCSV formats canonical CIDR strings for settings persistence.
func FormatSyslogAllowedCIDRsCSV(cidrs []string) string {
	return strings.Join(cidrs, ",")
}

// Validate validates and normalizes all syslog runtime settings fields.
func (s SyslogRuntimeSettings) Validate() (SyslogRuntimeSettings, error) {
	policy, err := NormalizeSyslogUnknownIPPolicy(s.UnknownIPPolicy)
	if err != nil {
		return SyslogRuntimeSettings{}, err
	}
	cidrs, _, err := ParseAndNormalizeSyslogCIDRs(s.AllowedCIDRs)
	if err != nil {
		return SyslogRuntimeSettings{}, err
	}
	if s.RateLimitPerIP < 0 || s.RateLimitPerIP > SyslogMaxRateLimitPerIP {
		return SyslogRuntimeSettings{}, fmt.Errorf("rate_limit_per_ip must be between 0 and %d", SyslogMaxRateLimitPerIP)
	}
	if s.RateBurstPerIP < 0 || s.RateBurstPerIP > SyslogMaxRateBurstPerIP {
		return SyslogRuntimeSettings{}, fmt.Errorf("rate_burst_per_ip must be between 0 and %d", SyslogMaxRateBurstPerIP)
	}
	if s.RateLimitPerIP > 0 && s.RateBurstPerIP < s.RateLimitPerIP {
		return SyslogRuntimeSettings{}, fmt.Errorf("rate_burst_per_ip (%d) must be >= rate_limit_per_ip (%d) when rate limiting is enabled", s.RateBurstPerIP, s.RateLimitPerIP)
	}
	return SyslogRuntimeSettings{
		UnknownIPPolicy: policy,
		AllowedCIDRs:    cidrs,
		RateLimitPerIP:  s.RateLimitPerIP,
		RateBurstPerIP:  s.RateBurstPerIP,
		AppLogsEnabled:  s.AppLogsEnabled,
	}, nil
}
