package importer

// This file defines the portable Native Export/Import envelope, ImportOptions,
// ImportResult, structured warnings, typed errors, and UID sanitization helpers.

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/domain"
)

// Export envelope format/version constants and supported import source formats.
const (
	NativeExportFormat  = "theia.monitoring.dashboard"
	NativeExportVersion = 1

	SourceFormatAuto    = "auto"
	SourceFormatNative  = "native"
	SourceFormatGrafana = "grafana"
)

// ExportEnvelope is the portable, instance-independent JSON format for Native export/import.
type ExportEnvelope struct {
	Format     string            `json:"format"`
	Version    int               `json:"version"`
	ExportedAt time.Time         `json:"exported_at"`
	Dashboard  ExportedDashboard `json:"dashboard"`
}

// ExportedDashboard contains only portable dashboard fields (strips id, is_builtin,
// builtin_version, created_by*, updated_by*, created_at, updated_at).
type ExportedDashboard struct {
	UID                string               `json:"uid"`
	Title              string               `json:"title"`
	Description        string               `json:"description,omitempty"`
	Folder             string               `json:"folder"`
	Tags               []string             `json:"tags"`
	RequiredPermission string               `json:"required_permission,omitempty"`
	SchemaVersion      int                  `json:"schema_version"`
	Spec               domain.DashboardSpec `json:"spec"`
}

// ImportOptions configures format detection and optional metadata overrides.
type ImportOptions struct {
	Format string // "", "auto", "native", "grafana"
	Folder string // optional override
	Title  string // optional override
	UID    string // optional explicit caller override (validated strictly, not silently rewritten)
}

// ImportWarning describes a non-fatal lossy conversion, normalization, or skipped construct.
type ImportWarning struct {
	Code       string `json:"code"`
	Path       string `json:"path"`
	PanelID    string `json:"panel_id,omitempty"`
	PanelTitle string `json:"panel_title,omitempty"`
	Message    string `json:"message"`
}

// ImportSummary reports quantitative translation outcomes.
// Invariant: PanelsImported + PanelsSkipped == PanelsTotal.
type ImportSummary struct {
	PanelsTotal       int `json:"panels_total"`
	PanelsImported    int `json:"panels_imported"`
	PanelsSkipped     int `json:"panels_skipped"`
	RowsImported      int `json:"rows_imported"`
	VariablesImported int `json:"variables_imported"`
	TargetsImported   int `json:"targets_imported"`
}

// ImportResult is returned by ImportDashboardJSON, POST /import/preview (200), and POST /import (201).
type ImportResult struct {
	SourceFormat               string                     `json:"source_format"`
	GrafanaSchemaVersion       *int                       `json:"grafana_schema_version,omitempty"`
	UIDConflict                bool                       `json:"uid_conflict"`
	ExistingDashboardIsBuiltin bool                       `json:"existing_dashboard_is_builtin"`
	Overwritten                bool                       `json:"overwritten"`
	Dashboard                  domain.MonitoringDashboard `json:"dashboard"`
	Summary                    ImportSummary              `json:"summary"`
	Warnings                   []ImportWarning            `json:"warnings"`
}

// ImportError carries a stable API error code for 400 responses.
type ImportError struct {
	Code    string // "invalid_import_json" | "unsupported_import_format" | "unsupported_export_version" | "invalid_request"
	Message string
}

// Error implements the error interface.
func (e *ImportError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// SanitizeDashboardUID converts an arbitrary string into a valid custom dashboard UID
// matching ^[a-z0-9][a-z0-9_-]{0,63}$ (without checking reserved names). Returns "" if
// no alphanumeric characters remain.
func SanitizeDashboardUID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(s))
	lastDash := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			b.WriteByte(c)
			lastDash = false
		case c == '_':
			if b.Len() > 0 {
				b.WriteByte('_')
				lastDash = false
			}
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}

	out := strings.Trim(b.String(), "-_")
	for len(out) > 0 && !isASCIIAlphaNum(out[0]) {
		out = out[1:]
	}
	if len(out) > domain.DashboardMaxUIDLength {
		out = strings.TrimRight(out[:domain.DashboardMaxUIDLength], "-_")
	}
	return out
}

func isASCIIAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// sanitizeImportedUID sanitizes a source dashboard UID so it is valid and non-reserved.
// When allowEmpty is true (native imports), an empty rawUID stays empty for server generation.
func sanitizeImportedUID(rawUID, fallbackTitle string, allowEmpty bool) (string, []ImportWarning) {
	trimmed := strings.TrimSpace(rawUID)
	if trimmed == "" {
		if allowEmpty {
			return "", nil
		}
		derived := deriveFallbackUID(fallbackTitle)
		return derived, []ImportWarning{{
			Code:    "uid_sanitized",
			Path:    "uid",
			Message: fmt.Sprintf("Generated dashboard UID %q from dashboard title because source UID was empty", derived),
		}}
	}

	lower := strings.ToLower(trimmed)
	if domain.IsReservedCustomDashboardUID(lower) {
		stripped := stripBuiltinPrefixes(lower)
		candidate := SanitizeDashboardUID(stripped)
		if candidate == "" || domain.IsReservedCustomDashboardUID(candidate) {
			candidate = deriveFallbackUID(fallbackTitle)
		}
		return candidate, []ImportWarning{{
			Code:    "reserved_uid_sanitized",
			Path:    "uid",
			Message: fmt.Sprintf("Sanitized reserved source UID %q to %q", rawUID, candidate),
		}}
	}

	sanitized := SanitizeDashboardUID(lower)
	if sanitized == "" || domain.IsReservedCustomDashboardUID(sanitized) {
		candidate := deriveFallbackUID(fallbackTitle)
		return candidate, []ImportWarning{{
			Code:    "uid_sanitized",
			Path:    "uid",
			Message: fmt.Sprintf("Sanitized invalid source UID %q to %q", rawUID, candidate),
		}}
	}
	if sanitized != lower {
		return sanitized, []ImportWarning{{
			Code:    "uid_sanitized",
			Path:    "uid",
			Message: fmt.Sprintf("Sanitized source UID %q to %q", rawUID, sanitized),
		}}
	}
	return sanitized, nil
}

func stripBuiltinPrefixes(s string) string {
	out := s
	for strings.HasPrefix(out, "builtin-") {
		out = strings.TrimPrefix(out, "builtin-")
	}
	return out
}

func deriveFallbackUID(title string) string {
	candidate := SanitizeDashboardUID(stripBuiltinPrefixes(strings.ToLower(strings.TrimSpace(title))))
	if candidate == "" || domain.IsReservedCustomDashboardUID(candidate) {
		return "imported-dashboard"
	}
	return candidate
}

func normalizeAllSentinel(val string) string {
	if strings.TrimSpace(val) == "$__all" {
		return "__all__"
	}
	return val
}

func stripSingleLineControlChars(s string) string {
	if !strings.ContainsAny(s, "\r\n\x00") {
		return strings.TrimSpace(s)
	}
	r := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\x00", "")
	return strings.TrimSpace(r.Replace(s))
}

func stripNUL(s string) string {
	if !strings.ContainsRune(s, '\x00') {
		return s
	}
	return strings.ReplaceAll(s, "\x00", "")
}

func truncateRunes(s string, max int) (string, bool) {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s, false
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:max])), true
}

func computeImportSummary(panels []domain.DashboardPanel, vars []domain.DashboardVariable, panelsSkipped int) ImportSummary {
	summary := ImportSummary{
		PanelsSkipped:     panelsSkipped,
		VariablesImported: len(vars),
	}
	for _, p := range panels {
		if p.Type == domain.DashboardPanelTypeRow {
			summary.RowsImported++
			continue
		}
		summary.PanelsImported++
		summary.TargetsImported += len(p.Targets)
	}
	summary.PanelsTotal = summary.PanelsImported + summary.PanelsSkipped
	return summary
}
