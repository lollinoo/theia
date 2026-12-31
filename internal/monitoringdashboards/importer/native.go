package importer

// This file implements Native ExportEnvelope construction, auto-detection across
// Native export envelopes, raw MonitoringDashboard JSON, and Grafana dashboard JSON,
// and Native dashboard import validation/normalization.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

// BuildExportEnvelope converts a MonitoringDashboard into a portable ExportEnvelope,
// stripping database and instance-local fields (id, is_builtin, builtin_version,
// created_by*, updated_by*, created_at, updated_at).
func BuildExportEnvelope(d *domain.MonitoringDashboard, now time.Time) ExportEnvelope {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	env := ExportEnvelope{
		Format:     NativeExportFormat,
		Version:    NativeExportVersion,
		ExportedAt: now,
		Dashboard: ExportedDashboard{
			Folder:        domain.DashboardDefaultFolder,
			Tags:          []string{},
			SchemaVersion: domain.DashboardCurrentSchemaVersion,
			Spec: domain.DashboardSpec{
				TimeRange: domain.DashboardTimeRange{
					From: domain.DashboardDefaultTimeFrom,
					To:   domain.DashboardDefaultTimeTo,
				},
				Timezone:  domain.DashboardDefaultTimezone,
				Variables: []domain.DashboardVariable{},
				Panels:    []domain.DashboardPanel{},
			},
		},
	}
	if d == nil {
		return env
	}

	folder := strings.TrimSpace(d.Folder)
	if folder == "" {
		folder = domain.DashboardDefaultFolder
	}
	schemaVersion := d.SchemaVersion
	if schemaVersion == 0 {
		schemaVersion = domain.DashboardCurrentSchemaVersion
	}

	tags := make([]string, len(d.Tags))
	copy(tags, d.Tags)

	spec := d.Spec
	if spec.Variables == nil {
		spec.Variables = []domain.DashboardVariable{}
	} else {
		vars := make([]domain.DashboardVariable, len(spec.Variables))
		copy(vars, spec.Variables)
		spec.Variables = vars
	}
	if spec.Panels == nil {
		spec.Panels = []domain.DashboardPanel{}
	} else {
		panels := make([]domain.DashboardPanel, len(spec.Panels))
		copy(panels, spec.Panels)
		spec.Panels = panels
	}

	env.Dashboard = ExportedDashboard{
		UID:                d.UID,
		Title:              d.Title,
		Description:        d.Description,
		Folder:             folder,
		Tags:               tags,
		RequiredPermission: d.RequiredPermission,
		SchemaVersion:      schemaVersion,
		Spec:               spec,
	}
	return env
}

// ImportDashboardJSON auto-detects and imports a Native ExportEnvelope, a raw Theia
// MonitoringDashboard JSON document, or a Grafana dashboard JSON document.
// Every successful return guarantees result.Dashboard.Validate() == nil and a non-nil Warnings slice.
func ImportDashboardJSON(raw []byte, opts ImportOptions) (*ImportResult, error) {
	formatOpt := strings.ToLower(strings.TrimSpace(opts.Format))
	if formatOpt == "" {
		formatOpt = SourceFormatAuto
	}
	switch formatOpt {
	case SourceFormatAuto, SourceFormatNative, SourceFormatGrafana:
	default:
		return nil, &ImportError{
			Code:    "unsupported_import_format",
			Message: fmt.Sprintf("unsupported import format %q: expected auto, native, or grafana", opts.Format),
		}
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, &ImportError{
			Code:    "invalid_import_json",
			Message: "import payload is empty",
		}
	}
	if trimmed[0] != '{' {
		return nil, &ImportError{
			Code:    "invalid_import_json",
			Message: "import payload must be a JSON object",
		}
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil, &ImportError{
			Code:    "invalid_import_json",
			Message: fmt.Sprintf("invalid JSON payload: %v", err),
		}
	}

	// 1. Native ExportEnvelope: root has "format": "theia.monitoring.dashboard".
	if rawFormat, hasFormat := root["format"]; hasFormat {
		var formatStr string
		if err := json.Unmarshal(rawFormat, &formatStr); err == nil && formatStr == NativeExportFormat {
			if formatOpt == SourceFormatGrafana {
				return nil, &ImportError{
					Code:    "unsupported_import_format",
					Message: "payload is a Theia native export envelope, not a Grafana dashboard",
				}
			}
			return importNativeEnvelope(root, opts)
		}
	}

	// 2. Raw Theia MonitoringDashboard JSON: has object "spec" and no top-level Grafana markers.
	if rawSpec, hasSpec := root["spec"]; hasSpec && isJSONObject(rawSpec) {
		_, hasPanels := root["panels"]
		_, hasSchemaVersion := root["schemaVersion"]
		_, hasTemplating := root["templating"]
		if !hasPanels && !hasSchemaVersion && !hasTemplating {
			if formatOpt == SourceFormatGrafana {
				return nil, &ImportError{
					Code:    "unsupported_import_format",
					Message: "payload is a raw Theia monitoring dashboard, not a Grafana dashboard",
				}
			}
			var exported ExportedDashboard
			if err := json.Unmarshal(trimmed, &exported); err != nil {
				return nil, &ImportError{
					Code:    "invalid_import_json",
					Message: fmt.Sprintf("invalid Theia dashboard JSON: %v", err),
				}
			}
			return finalizeNativeImport(exported, opts)
		}
	}

	// 3. Grafana Dashboard JSON: has panels, schemaVersion, templating, __inputs, or legacy rows.
	if hasAnyKey(root, "panels", "schemaVersion", "templating", "__inputs", "rows") {
		if formatOpt == SourceFormatNative {
			return nil, &ImportError{
				Code:    "unsupported_import_format",
				Message: "payload looks like a Grafana dashboard, not a Theia native dashboard",
			}
		}
		return importGrafanaDashboard(trimmed, opts)
	}

	return nil, &ImportError{
		Code:    "unsupported_import_format",
		Message: "unrecognized dashboard JSON: expected Theia export envelope or Grafana dashboard JSON",
	}
}

func importNativeEnvelope(root map[string]json.RawMessage, opts ImportOptions) (*ImportResult, error) {
	rawVersion, hasVersion := root["version"]
	if !hasVersion {
		return nil, &ImportError{
			Code:    "unsupported_export_version",
			Message: fmt.Sprintf("native export envelope missing required version %d", NativeExportVersion),
		}
	}
	var version int
	if err := json.Unmarshal(rawVersion, &version); err != nil {
		return nil, &ImportError{
			Code:    "unsupported_export_version",
			Message: "native export envelope version must be an integer",
		}
	}
	if version != NativeExportVersion {
		return nil, &ImportError{
			Code:    "unsupported_export_version",
			Message: fmt.Sprintf("unsupported native export version %d (supported: %d)", version, NativeExportVersion),
		}
	}

	rawDash, hasDash := root["dashboard"]
	if !hasDash || !isJSONObject(rawDash) {
		return nil, &ImportError{
			Code:    "invalid_import_json",
			Message: "native export envelope requires a dashboard JSON object",
		}
	}

	var exported ExportedDashboard
	if err := json.Unmarshal(rawDash, &exported); err != nil {
		return nil, &ImportError{
			Code:    "invalid_import_json",
			Message: fmt.Sprintf("invalid native dashboard object: %v", err),
		}
	}
	return finalizeNativeImport(exported, opts)
}

func finalizeNativeImport(exported ExportedDashboard, opts ImportOptions) (*ImportResult, error) {
	warnings := []ImportWarning{}

	d := domain.MonitoringDashboard{
		UID:                exported.UID,
		Title:              exported.Title,
		Description:        exported.Description,
		Folder:             exported.Folder,
		Tags:               exported.Tags,
		IsBuiltin:          false,
		BuiltinVersion:     0,
		RequiredPermission: exported.RequiredPermission,
		SchemaVersion:      exported.SchemaVersion,
		Spec:               exported.Spec,
	}

	// Normalize legacy Grafana "$__all" sentinel in variable defaults.
	for i := range d.Spec.Variables {
		d.Spec.Variables[i].DefaultValue = normalizeAllSentinel(d.Spec.Variables[i].DefaultValue)
	}

	if title := strings.TrimSpace(opts.Title); title != "" {
		d.Title = title
	}
	if folder := strings.TrimSpace(opts.Folder); folder != "" {
		d.Folder = folder
	}

	if explicitUID := strings.TrimSpace(opts.UID); explicitUID != "" {
		// Explicit caller override is validated strictly without silent rewriting.
		d.UID = explicitUID
	} else if d.UID != "" && domain.IsReservedCustomDashboardUID(d.UID) {
		sanitized, uidWarnings := sanitizeImportedUID(d.UID, d.Title, true)
		d.UID = sanitized
		warnings = append(warnings, uidWarnings...)
	}

	if err := d.Validate(); err != nil {
		return nil, &ImportError{
			Code:    "invalid_request",
			Message: err.Error(),
		}
	}

	return &ImportResult{
		SourceFormat: SourceFormatNative,
		Dashboard:    d,
		Summary:      computeImportSummary(d.Spec.Panels, d.Spec.Variables, 0),
		Warnings:     warnings,
	}, nil
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

func hasAnyKey(m map[string]json.RawMessage, keys ...string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}
