package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

func intPtr(v int) *int             { return &v }
func float64Ptr(v float64) *float64 { return &v }
func boolPtr(v bool) *bool          { return &v }

func hasWarning(warnings []ImportWarning, code string) bool {
	for _, w := range warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}

func hasWarningForPanel(warnings []ImportWarning, code, panelID string) bool {
	for _, w := range warnings {
		if w.Code == code && w.PanelID == panelID {
			return true
		}
	}
	return false
}

func findPanel(panels []domain.DashboardPanel, id string) *domain.DashboardPanel {
	for i := range panels {
		if panels[i].ID == id {
			return &panels[i]
		}
	}
	return nil
}

func findVariable(vars []domain.DashboardVariable, name string) *domain.DashboardVariable {
	for i := range vars {
		if vars[i].Name == name {
			return &vars[i]
		}
	}
	return nil
}

func assertNoCarriageReturnsInTargets(t *testing.T, panels []domain.DashboardPanel) {
	t.Helper()
	for _, p := range panels {
		for _, target := range p.Targets {
			if strings.ContainsRune(target.Expr, '\r') {
				t.Fatalf("panel %s target %s still contains CR (\\r) in expr", p.ID, target.RefID)
			}
		}
	}
}

func TestGrafanaGolden_MikroTikGraphs(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "grafana", "mikrotik-metrics", "mikrotik-graphs.json"))
	if err != nil {
		t.Fatalf("read mikrotik-graphs.json: %v", err)
	}

	res, err := ImportDashboardJSON(raw, ImportOptions{})
	if err != nil {
		t.Fatalf("ImportDashboardJSON failed: %v", err)
	}

	if res.SourceFormat != SourceFormatGrafana {
		t.Fatalf("SourceFormat = %q, want %q", res.SourceFormat, SourceFormatGrafana)
	}
	if res.GrafanaSchemaVersion == nil || *res.GrafanaSchemaVersion != 42 {
		t.Fatalf("GrafanaSchemaVersion = %v, want 42", res.GrafanaSchemaVersion)
	}
	if err := res.Dashboard.Validate(); err != nil {
		t.Fatalf("Dashboard.Validate() failed: %v", err)
	}
	if res.Warnings == nil {
		t.Fatalf("Warnings must be non-nil")
	}

	// Exact summary counts for mikrotik-graphs.json.
	if res.Summary.PanelsTotal != 18 || res.Summary.PanelsImported != 18 || res.Summary.PanelsSkipped != 0 {
		t.Fatalf("panel counts = %+v, want total=18 imported=18 skipped=0", res.Summary)
	}
	if res.Summary.RowsImported != 5 {
		t.Fatalf("RowsImported = %d, want 5", res.Summary.RowsImported)
	}
	if res.Summary.VariablesImported != 2 {
		t.Fatalf("VariablesImported = %d, want 2", res.Summary.VariablesImported)
	}
	if res.Summary.TargetsImported < 18 {
		t.Fatalf("TargetsImported = %d, want >= 18", res.Summary.TargetsImported)
	}
	assertNoCarriageReturnsInTargets(t, res.Dashboard.Spec.Panels)

	// Variables: DS_PROMETHEUS + routerboard.
	if v := findVariable(res.Dashboard.Spec.Variables, "DS_PROMETHEUS"); v == nil || v.Type != domain.DashboardVariableTypeDatasource || v.DatasourceKind != domain.DatasourceKindMetrics {
		t.Fatalf("unexpected DS_PROMETHEUS variable: %+v", v)
	}
	if v := findVariable(res.Dashboard.Spec.Variables, "routerboard"); v == nil || v.Type != domain.DashboardVariableTypeQuery || v.DatasourceUID != "$DS_PROMETHEUS" {
		t.Fatalf("unexpected routerboard variable: %+v", v)
	}

	// Expected warnings.
	if !hasWarningForPanel(res.Warnings, "reduce_calc_normalized", "panel-102") {
		t.Fatalf("expected reduce_calc_normalized warning for panel-102")
	}
	if !hasWarningForPanel(res.Warnings, "unsupported_override_property", "panel-120") {
		t.Fatalf("expected unsupported_override_property warning for panel-120 (custom.width)")
	}
	if !hasWarning(res.Warnings, "unsupported_target_interval") {
		t.Fatalf("expected unsupported_target_interval warning (15s)")
	}
	if !hasWarning(res.Warnings, "unsupported_dashboard_links") {
		t.Fatalf("expected unsupported_dashboard_links warning")
	}

	// Specific panel assertions: P102, P119, P120.
	p102 := findPanel(res.Dashboard.Spec.Panels, "panel-102")
	if p102 == nil {
		t.Fatalf("panel-102 missing")
	}
	if p102.Options.ReduceCalc != "lastNotNull" {
		t.Fatalf("panel-102 ReduceCalc = %q, want lastNotNull", p102.Options.ReduceCalc)
	}
	if len(p102.Options.Transformations) != 1 || p102.Options.Transformations[0].ID != "renameByRegex" {
		t.Fatalf("panel-102 transformations = %+v, want [renameByRegex]", p102.Options.Transformations)
	}

	p119 := findPanel(res.Dashboard.Spec.Panels, "panel-119")
	if p119 == nil {
		t.Fatalf("panel-119 missing")
	}
	if len(p119.Options.ValueMappings) != 2 ||
		p119.Options.ValueMappings[0].Match != "1" || p119.Options.ValueMappings[0].Text != "Up" ||
		p119.Options.ValueMappings[1].Match != "2" || p119.Options.ValueMappings[1].Text != "Down" {
		t.Fatalf("panel-119 value mappings = %+v, want 1->Up, 2->Down", p119.Options.ValueMappings)
	}

	p120 := findPanel(res.Dashboard.Spec.Panels, "panel-120")
	if p120 == nil {
		t.Fatalf("panel-120 missing")
	}
	if p120.Options.Unit != "Mbits" {
		t.Fatalf("panel-120 unit = %q, want Mbits", p120.Options.Unit)
	}
	if len(p120.Options.Transformations) != 1 || p120.Options.Transformations[0].ID != "organize" {
		t.Fatalf("panel-120 transformations = %+v, want [organize]", p120.Options.Transformations)
	}
}

func TestGrafanaGolden_MikroTikLogs(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "grafana", "mikrotik-metrics", "mikrotik-logs.json"))
	if err != nil {
		t.Fatalf("read mikrotik-logs.json: %v", err)
	}

	res, err := ImportDashboardJSON(raw, ImportOptions{})
	if err != nil {
		t.Fatalf("ImportDashboardJSON failed: %v", err)
	}

	if res.SourceFormat != SourceFormatGrafana {
		t.Fatalf("SourceFormat = %q, want %q", res.SourceFormat, SourceFormatGrafana)
	}
	if res.GrafanaSchemaVersion == nil || *res.GrafanaSchemaVersion != 42 {
		t.Fatalf("GrafanaSchemaVersion = %v, want 42", res.GrafanaSchemaVersion)
	}
	if err := res.Dashboard.Validate(); err != nil {
		t.Fatalf("Dashboard.Validate() failed: %v", err)
	}

	if res.Summary.PanelsTotal != 6 || res.Summary.PanelsImported != 6 || res.Summary.PanelsSkipped != 0 {
		t.Fatalf("panel counts = %+v, want total=6 imported=6 skipped=0", res.Summary)
	}
	if res.Summary.RowsImported != 3 {
		t.Fatalf("RowsImported = %d, want 3", res.Summary.RowsImported)
	}
	if res.Summary.VariablesImported != 6 {
		t.Fatalf("VariablesImported = %d, want 6", res.Summary.VariablesImported)
	}
	if res.Summary.TargetsImported != 6 {
		t.Fatalf("TargetsImported = %d, want 6", res.Summary.TargetsImported)
	}
	assertNoCarriageReturnsInTargets(t, res.Dashboard.Spec.Panels)

	// All 6 targets must be logs kind.
	for _, p := range res.Dashboard.Spec.Panels {
		if p.Type == domain.DashboardPanelTypeRow {
			continue
		}
		for _, target := range p.Targets {
			if target.Kind != domain.PanelTargetKindLogs {
				t.Fatalf("panel %s target %s kind = %q, want logs", p.ID, target.RefID, target.Kind)
			}
		}
	}

	// Variables: topics (19 CSV options, DefaultValue "__all__"), exclude (sentinel preserved).
	topics := findVariable(res.Dashboard.Spec.Variables, "topics")
	if topics == nil || len(topics.Options) != 19 || topics.DefaultValue != "__all__" {
		t.Fatalf("unexpected topics variable: %+v", topics)
	}
	excl := findVariable(res.Dashboard.Spec.Variables, "exclude")
	if excl == nil || excl.DefaultValue != "__never_match_mikrotik_logs__" {
		t.Fatalf("unexpected exclude variable: %+v", excl)
	}
	rb := findVariable(res.Dashboard.Spec.Variables, "routerboard")
	if rb == nil || rb.Query != `label_values({job="syslog"}, routerboard)` {
		t.Fatalf("unexpected routerboard variable: %+v", rb)
	}

	// Expected warnings.
	if !hasWarning(res.Warnings, "loki_variable_query_translated") {
		t.Fatalf("expected loki_variable_query_translated warning")
	}
	if !hasWarning(res.Warnings, "sentinel_variable_value") {
		t.Fatalf("expected sentinel_variable_value warning")
	}
	if !hasWarning(res.Warnings, "logql_query_requires_review") {
		t.Fatalf("expected logql_query_requires_review warning")
	}
	if !hasWarningForPanel(res.Warnings, "unsupported_panel_option", "panel-208") {
		t.Fatalf("expected unsupported_panel_option warning for panel-208")
	}

	// P208 logs options.
	p208 := findPanel(res.Dashboard.Spec.Panels, "panel-208")
	if p208 == nil || p208.Options.LogsOptions == nil || p208.Options.LogsOptions.SortOrder != "desc" {
		t.Fatalf("unexpected panel-208 logs options: %+v", p208)
	}
}

func TestGrafanaGolden_TheiaMetricsDashboard(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "grafana", "theia-metrics", "dashboard.json"))
	if err != nil {
		t.Fatalf("read theia-metrics/dashboard.json: %v", err)
	}

	res, err := ImportDashboardJSON(raw, ImportOptions{})
	if err != nil {
		t.Fatalf("ImportDashboardJSON failed: %v", err)
	}

	if res.SourceFormat != SourceFormatGrafana {
		t.Fatalf("SourceFormat = %q, want %q", res.SourceFormat, SourceFormatGrafana)
	}
	if res.GrafanaSchemaVersion == nil || *res.GrafanaSchemaVersion != 42 {
		t.Fatalf("GrafanaSchemaVersion = %v, want 42", res.GrafanaSchemaVersion)
	}
	if err := res.Dashboard.Validate(); err != nil {
		t.Fatalf("Dashboard.Validate() failed: %v", err)
	}

	if res.Summary.PanelsTotal != 65 || res.Summary.PanelsImported != 65 || res.Summary.PanelsSkipped != 0 {
		t.Fatalf("panel counts = %+v, want total=65 imported=65 skipped=0", res.Summary)
	}
	if res.Summary.RowsImported != 12 {
		t.Fatalf("RowsImported = %d, want 12", res.Summary.RowsImported)
	}
	if res.Summary.VariablesImported != 10 {
		t.Fatalf("VariablesImported = %d, want 10 (synthesized DS_PROMETHEUS + 9 query vars)", res.Summary.VariablesImported)
	}
	if res.Summary.TargetsImported < 65 {
		t.Fatalf("TargetsImported = %d, want >= 65", res.Summary.TargetsImported)
	}
	assertNoCarriageReturnsInTargets(t, res.Dashboard.Spec.Panels)

	// Synthesized DS_PROMETHEUS at index 0.
	if res.Dashboard.Spec.Variables[0].Name != "DS_PROMETHEUS" ||
		res.Dashboard.Spec.Variables[0].Type != domain.DashboardVariableTypeDatasource ||
		res.Dashboard.Spec.Variables[0].DatasourceKind != domain.DatasourceKindMetrics {
		t.Fatalf("unexpected synthesized variable[0]: %+v", res.Dashboard.Spec.Variables[0])
	}

	// Expected warnings.
	if !hasWarning(res.Warnings, "synthesized_datasource_variable") {
		t.Fatalf("expected synthesized_datasource_variable warning")
	}
	if !hasWarningForPanel(res.Warnings, "value_mapping_comparison_normalized", "panel-9") ||
		!hasWarningForPanel(res.Warnings, "value_mapping_comparison_normalized", "panel-54") {
		t.Fatalf("expected value_mapping_comparison_normalized warnings for panel-9 and panel-54")
	}
	if !hasWarningForPanel(res.Warnings, "unsupported_override_matcher", "panel-6") {
		t.Fatalf("expected unsupported_override_matcher warning for panel-6 (byNames)")
	}
	for _, pid := range []string{"panel-14", "panel-15", "panel-16", "panel-18"} {
		if !hasWarningForPanel(res.Warnings, "duplicate_override_merged", pid) {
			t.Fatalf("expected duplicate_override_merged warning for %s", pid)
		}
	}
	if !hasWarning(res.Warnings, "unsupported_target_interval") {
		t.Fatalf("expected unsupported_target_interval warning (unitless \"5\")")
	}
	if !hasWarning(res.Warnings, "legend_format_auto_stripped") {
		t.Fatalf("expected legend_format_auto_stripped warning")
	}

	// P9 comparison mapping normalization: "> 0" -> range { from: 0.000001 }.
	p9 := findPanel(res.Dashboard.Spec.Panels, "panel-9")
	if p9 == nil || len(p9.Options.ValueMappings) != 2 {
		t.Fatalf("unexpected panel-9 mappings: %+v", p9)
	}
	if p9.Options.ValueMappings[1].Type != "range" || p9.Options.ValueMappings[1].From == nil || *p9.Options.ValueMappings[1].From != 0.000001 {
		t.Fatalf("panel-9 normalized mapping = %+v, want range from=0.000001", p9.Options.ValueMappings[1])
	}

	// P34 heatmap scale.
	p34 := findPanel(res.Dashboard.Spec.Panels, "panel-34")
	if p34 == nil || p34.Options.HeatmapScale == nil {
		t.Fatalf("panel-34 heatmap scale missing")
	}
	hs := p34.Options.HeatmapScale
	if hs.Scale != "exponential" || hs.Exponent == nil || *hs.Exponent != 0.5 ||
		hs.Steps == nil || *hs.Steps != 64 || hs.FilterLE == nil || *hs.FilterLE != 1e-9 {
		t.Fatalf("unexpected panel-34 heatmap_scale: %+v", hs)
	}

	// P24 transformations: seriesToRows + organize + sortBy.
	p24 := findPanel(res.Dashboard.Spec.Panels, "panel-24")
	if p24 == nil || len(p24.Options.Transformations) != 3 ||
		p24.Options.Transformations[0].ID != "seriesToRows" ||
		p24.Options.Transformations[1].ID != "organize" ||
		p24.Options.Transformations[2].ID != "sortBy" {
		t.Fatalf("unexpected panel-24 transformations: %+v", p24)
	}
}

func TestNativeExportImport_RoundTripEquality(t *testing.T) {
	actor := "user-42"
	now := time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
	orig := domain.MonitoringDashboard{
		ID:                 "db-uuid-123",
		UID:                "edge-routers-ops",
		Title:              "Edge Routers Operations",
		Description:        "Portable custom NOC view",
		Folder:             "Core",
		Tags:               []string{"noc", "edge"},
		IsBuiltin:          false,
		BuiltinVersion:     0,
		RequiredPermission: domain.PermissionMonitoringRead,
		SchemaVersion:      domain.DashboardCurrentSchemaVersion,
		CreatedBy:          &actor,
		CreatedByUsername:  "alice",
		UpdatedBy:          &actor,
		UpdatedByUsername:  "alice",
		CreatedAt:          now.Add(-time.Hour),
		UpdatedAt:          now,
		Spec: domain.DashboardSpec{
			TimeRange: domain.DashboardTimeRange{From: "now-6h", To: "now"},
			Refresh:   "30s",
			Timezone:  "utc",
			Variables: []domain.DashboardVariable{
				{
					Name:           "device_id",
					Label:          "Device",
					Type:           domain.DashboardVariableTypeTopology,
					TopologySource: "device",
					IncludeAll:     true,
					DefaultValue:   "__all__",
				},
			},
			Panels: []domain.DashboardPanel{
				{
					ID:      "row-1",
					Type:    domain.DashboardPanelTypeRow,
					Title:   "Health",
					GridPos: domain.PanelGridPos{X: 0, Y: 0, W: 24, H: 1},
				},
				{
					ID:            "panel-1",
					Type:          domain.DashboardPanelTypeTimeSeries,
					Title:         "CPU Utilization",
					GridPos:       domain.PanelGridPos{X: 0, Y: 1, W: 12, H: 8},
					DatasourceUID: "$DS_PROMETHEUS",
					Targets: []domain.PanelTarget{
						{
							RefID:        "A",
							Kind:         domain.PanelTargetKindMetrics,
							Expr:         `theia_device_cpu_utilization_percent{device_id="$device_id"}`,
							LegendFormat: "{{hostname}}",
						},
					},
					Options: domain.PanelOptions{
						Unit:     "percent",
						Decimals: intPtr(1),
						Min:      float64Ptr(0),
						Max:      float64Ptr(100),
						Legend:   &domain.PanelLegendOptions{Show: true, Placement: "bottom", DisplayMode: "list"},
					},
				},
			},
		},
	}

	env := BuildExportEnvelope(&orig, now)
	if env.Format != NativeExportFormat || env.Version != NativeExportVersion {
		t.Fatalf("unexpected envelope header: format=%q version=%d", env.Format, env.Version)
	}

	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("json.Marshal(env): %v", err)
	}

	// Verify DB/instance-local fields are absent from exported JSON.
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		t.Fatalf("unmarshal envelope map: %v", err)
	}
	dashMap := rawMap["dashboard"].(map[string]any)
	for _, forbidden := range []string{"id", "is_builtin", "builtin_version", "created_by", "created_by_username", "updated_by", "updated_by_username", "created_at", "updated_at"} {
		if _, exists := dashMap[forbidden]; exists {
			t.Fatalf("exported dashboard must not contain instance-local field %q", forbidden)
		}
	}

	res, err := ImportDashboardJSON(raw, ImportOptions{})
	if err != nil {
		t.Fatalf("ImportDashboardJSON failed: %v", err)
	}
	if res.SourceFormat != SourceFormatNative {
		t.Fatalf("SourceFormat = %q, want %q", res.SourceFormat, SourceFormatNative)
	}
	if res.Warnings == nil || len(res.Warnings) != 0 {
		t.Fatalf("expected empty non-nil Warnings, got %+v", res.Warnings)
	}

	// Verify instance-local fields are stripped on import.
	got := res.Dashboard
	if got.ID != "" || got.IsBuiltin || got.BuiltinVersion != 0 || got.CreatedBy != nil || got.UpdatedBy != nil || !got.CreatedAt.IsZero() || !got.UpdatedAt.IsZero() {
		t.Fatalf("instance-local fields were not stripped: %+v", got)
	}

	// Verify portable fields round-trip identically.
	wantPortable := ExportedDashboard{
		UID:                orig.UID,
		Title:              orig.Title,
		Description:        orig.Description,
		Folder:             orig.Folder,
		Tags:               orig.Tags,
		RequiredPermission: orig.RequiredPermission,
		SchemaVersion:      orig.SchemaVersion,
		Spec:               orig.Spec,
	}
	gotPortable := ExportedDashboard{
		UID:                got.UID,
		Title:              got.Title,
		Description:        got.Description,
		Folder:             got.Folder,
		Tags:               got.Tags,
		RequiredPermission: got.RequiredPermission,
		SchemaVersion:      got.SchemaVersion,
		Spec:               got.Spec,
	}
	if !reflect.DeepEqual(gotPortable, wantPortable) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", gotPortable, wantPortable)
	}

	// Verify ImportResult JSON serialization includes reconciled fields and [] warnings.
	resJSON, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal ImportResult: %v", err)
	}
	if !strings.Contains(string(resJSON), `"warnings":[]`) ||
		!strings.Contains(string(resJSON), `"uid_conflict":false`) ||
		!strings.Contains(string(resJSON), `"existing_dashboard_is_builtin":false`) ||
		!strings.Contains(string(resJSON), `"overwritten":false`) {
		t.Fatalf("ImportResult JSON missing reconciled keys: %s", string(resJSON))
	}
}

func TestNativeImport_BuiltinExportSanitizesUIDAndNormalizesAll(t *testing.T) {
	builtin := domain.MonitoringDashboard{
		ID:             "builtin-id",
		UID:            domain.BuiltinDashboardUIDTheiaMetrics,
		Title:          "Theia Metrics",
		Folder:         "System",
		IsBuiltin:      true,
		BuiltinVersion: 2,
		SchemaVersion:  1,
		Spec: domain.DashboardSpec{
			Variables: []domain.DashboardVariable{
				{Name: "job", Type: domain.DashboardVariableTypeTextbox, DefaultValue: "$__all"},
			},
			Panels: []domain.DashboardPanel{
				{
					ID:      "p-1",
					Type:    domain.DashboardPanelTypeStat,
					Title:   "Up",
					GridPos: domain.PanelGridPos{X: 0, Y: 0, W: 6, H: 4},
					Targets: []domain.PanelTarget{{RefID: "A", Kind: domain.PanelTargetKindMetrics, Expr: "up"}},
				},
			},
		},
	}

	raw, err := json.Marshal(BuildExportEnvelope(&builtin, time.Now()))
	if err != nil {
		t.Fatalf("marshal builtin export: %v", err)
	}

	res, err := ImportDashboardJSON(raw, ImportOptions{})
	if err != nil {
		t.Fatalf("import builtin export failed: %v", err)
	}
	if res.Dashboard.UID != "theia-metrics" {
		t.Fatalf("UID = %q, want theia-metrics", res.Dashboard.UID)
	}
	if res.Dashboard.IsBuiltin || res.Dashboard.BuiltinVersion != 0 {
		t.Fatalf("imported builtin must become editable custom dashboard")
	}
	if res.Dashboard.Spec.Variables[0].DefaultValue != "__all__" {
		t.Fatalf("DefaultValue = %q, want __all__", res.Dashboard.Spec.Variables[0].DefaultValue)
	}
	if !hasWarning(res.Warnings, "reserved_uid_sanitized") {
		t.Fatalf("expected reserved_uid_sanitized warning")
	}

	// Explicit caller opts.UID with reserved value must be rejected strictly (not sanitized).
	_, err = ImportDashboardJSON(raw, ImportOptions{UID: "import"})
	var ie *ImportError
	if !errors.As(err, &ie) || ie.Code != "invalid_request" {
		t.Fatalf("expected invalid_request for explicit reserved opts.UID, got %v", err)
	}
}

func TestNativeImport_RawMonitoringDashboardAutoDetect(t *testing.T) {
	rawDash := domain.MonitoringDashboard{
		ID:        "old-id",
		UID:       "raw-custom",
		Title:     "Raw Dashboard",
		IsBuiltin: false,
		Spec: domain.DashboardSpec{
			Panels: []domain.DashboardPanel{
				{
					ID:      "p-1",
					Type:    domain.DashboardPanelTypeStat,
					Title:   "Metric",
					GridPos: domain.PanelGridPos{X: 0, Y: 0, W: 6, H: 4},
					Targets: []domain.PanelTarget{{RefID: "A", Kind: domain.PanelTargetKindMetrics, Expr: "up"}},
				},
			},
		},
	}
	raw, _ := json.Marshal(rawDash)

	res, err := ImportDashboardJSON(raw, ImportOptions{Folder: "Imported Custom", Title: "Renamed"})
	if err != nil {
		t.Fatalf("raw MonitoringDashboard import failed: %v", err)
	}
	if res.SourceFormat != SourceFormatNative || res.Dashboard.ID != "" || res.Dashboard.Folder != "Imported Custom" || res.Dashboard.Title != "Renamed" {
		t.Fatalf("unexpected raw import result: %+v", res.Dashboard)
	}
}

func TestGrafanaImport_NestedCollapsedRowFlattening(t *testing.T) {
	payload := `{
		"schemaVersion": 40,
		"uid": "nested-rows-test",
		"title": "Nested Rows",
		"panels": [
			{
				"id": 1,
				"type": "row",
				"title": "Collapsed Section",
				"collapsed": true,
				"gridPos": {"x": 0, "y": 0, "w": 24, "h": 1},
				"panels": [
					{
						"id": 2,
						"type": "stat",
						"title": "Child Left",
						"gridPos": {"x": 0, "y": 0, "w": 12, "h": 4},
						"targets": [{"refId": "A", "expr": "up"}]
					},
					{
						"id": 3,
						"type": "stat",
						"title": "Child Right",
						"gridPos": {"x": 12, "y": 0, "w": 12, "h": 4},
						"targets": [{"refId": "A", "expr": "up"}]
					}
				]
			},
			{
				"id": 4,
				"type": "timeseries",
				"title": "Below Collapsed Row",
				"gridPos": {"x": 0, "y": 1, "w": 24, "h": 8},
				"targets": [{"refId": "A", "expr": "rate(http_requests_total[5m])"}]
			}
		]
	}`

	res, err := ImportDashboardJSON([]byte(payload), ImportOptions{})
	if err != nil {
		t.Fatalf("nested row import failed: %v", err)
	}
	if err := res.Dashboard.Validate(); err != nil {
		t.Fatalf("Validate() failed: %v", err)
	}
	if res.Summary.RowsImported != 1 || res.Summary.PanelsImported != 3 || res.Summary.PanelsTotal != 3 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}
	if len(res.Dashboard.Spec.Panels) != 4 {
		t.Fatalf("len(Panels) = %d, want 4", len(res.Dashboard.Spec.Panels))
	}

	row := res.Dashboard.Spec.Panels[0]
	c1 := res.Dashboard.Spec.Panels[1]
	c2 := res.Dashboard.Spec.Panels[2]
	below := res.Dashboard.Spec.Panels[3]

	if !row.Collapsed || row.GridPos.Y != 0 {
		t.Fatalf("unexpected row: %+v", row)
	}
	if c1.GridPos.Y != 1 || c2.GridPos.Y != 1 {
		t.Fatalf("nested children should sit at y=1 directly under row, got c1.y=%d c2.y=%d", c1.GridPos.Y, c2.GridPos.Y)
	}
	if below.GridPos.Y < 5 {
		t.Fatalf("subsequent panel should shift below flattened children (y >= 5), got y=%d", below.GridPos.Y)
	}
}

func TestGrafanaImport_EdgeCasesAndErrors(t *testing.T) {
	t.Run("legacy schemaVersion, unsupported plugin, zero targets, reserved UID, grid clamping", func(t *testing.T) {
		payload := `{
			"schemaVersion": 30,
			"uid": "import",
			"title": "Edge Case Board",
			"refresh": "7s",
			"timezone": "America/New_York",
			"templating": {
				"list": [
					{"name": "step", "type": "interval", "query": "1m,5m"},
					{"name": "env", "type": "constant", "query": "prod"},
					{"name": "adhoc", "type": "adhoc"}
				]
			},
			"panels": [
				{
					"id": 10,
					"type": "piechart",
					"title": "Unsupported Pie",
					"gridPos": {"x": 0, "y": 0, "w": 12, "h": 8},
					"targets": [{"refId": "A", "expr": "up"}]
				},
				{
					"id": 11,
					"type": "stat",
					"title": "Empty Targets Panel",
					"gridPos": {"x": 12, "y": 0, "w": 12, "h": 8},
					"targets": [{"refId": "A", "expr": "   "}]
				},
				{
					"id": 12,
					"type": "timeseries",
					"title": "Valid Clamped Panel",
					"gridPos": {"x": 20, "y": -2, "w": 10, "h": 99},
					"targets": [{"refId": "A", "expr": "up\r\n"}]
				}
			]
		}`

		res, err := ImportDashboardJSON([]byte(payload), ImportOptions{})
		if err != nil {
			t.Fatalf("edge case import failed: %v", err)
		}
		if err := res.Dashboard.Validate(); err != nil {
			t.Fatalf("Validate() failed: %v", err)
		}
		if res.Dashboard.UID != "edge-case-board" {
			t.Fatalf("UID = %q, want edge-case-board", res.Dashboard.UID)
		}
		if res.Summary.PanelsTotal != 3 || res.Summary.PanelsImported != 1 || res.Summary.PanelsSkipped != 2 {
			t.Fatalf("summary = %+v, want total=3 imported=1 skipped=2", res.Summary)
		}
		for _, code := range []string{
			"grafana_schema_version_legacy",
			"reserved_uid_sanitized",
			"unsupported_refresh_interval",
			"unsupported_timezone",
			"variable_type_approximated",
			"unsupported_variable_type",
			"unsupported_panel_type",
			"empty_target_expr",
			"panel_skipped_no_targets",
			"grid_pos_clamped",
		} {
			if !hasWarning(res.Warnings, code) {
				t.Fatalf("missing expected warning code %q", code)
			}
		}
	})

	t.Run("missing schemaVersion and invalid UID sanitized", func(t *testing.T) {
		payload := `{"uid": "Bad UID!!", "title": "Clean", "panels": []}`
		res, err := ImportDashboardJSON([]byte(payload), ImportOptions{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.GrafanaSchemaVersion != nil {
			t.Fatalf("expected nil GrafanaSchemaVersion")
		}
		if res.Dashboard.UID != "bad-uid" {
			t.Fatalf("UID = %q, want bad-uid", res.Dashboard.UID)
		}
		if !hasWarning(res.Warnings, "grafana_schema_version_missing") || !hasWarning(res.Warnings, "uid_sanitized") {
			t.Fatalf("missing expected warnings: %+v", res.Warnings)
		}
	})

	t.Run("malformed and unsupported inputs return typed ImportError", func(t *testing.T) {
		cases := []struct {
			name     string
			raw      string
			opts     ImportOptions
			wantCode string
		}{
			{"empty", "   ", ImportOptions{}, "invalid_import_json"},
			{"array", "[]", ImportOptions{}, "invalid_import_json"},
			{"malformed", "{bad", ImportOptions{}, "invalid_import_json"},
			{"unknown object", `{"hello":"world"}`, ImportOptions{}, "unsupported_import_format"},
			{"bad format opt", `{"panels":[]}`, ImportOptions{Format: "xml"}, "unsupported_import_format"},
			{"native forced on grafana", `{"schemaVersion":42,"panels":[]}`, ImportOptions{Format: SourceFormatNative}, "unsupported_import_format"},
			{"grafana forced on native", `{"format":"theia.monitoring.dashboard","version":1,"dashboard":{}}`, ImportOptions{Format: SourceFormatGrafana}, "unsupported_import_format"},
			{"bad export version", `{"format":"theia.monitoring.dashboard","version":99,"dashboard":{}}`, ImportOptions{}, "unsupported_export_version"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := ImportDashboardJSON([]byte(tc.raw), tc.opts)
				var ie *ImportError
				if !errors.As(err, &ie) {
					t.Fatalf("expected *ImportError, got %T (%v)", err, err)
				}
				if ie.Code != tc.wantCode {
					t.Fatalf("error code = %q, want %q (msg=%q)", ie.Code, tc.wantCode, ie.Message)
				}
			})
		}
	})
}

func TestGrafanaImport_DatasourceRefsAndNonDSVars(t *testing.T) {
	payload := `{
		"schemaVersion": 40,
		"uid": "ds-refs-regression",
		"title": "Datasource Refs Regression",
		"templating": {
			"list": [
				{
					"name": "prom",
					"type": "datasource",
					"query": "prometheus",
					"current": {"text": "Prometheus", "value": "PBFA97CFB590B2093"}
				},
				{
					"name": "loki",
					"type": "datasource",
					"query": "loki",
					"current": {"text": "Loki", "value": "LOKI-LOCAL-UID-999"}
				},
				{
					"name": "host",
					"type": "query",
					"datasource": {"uid": "$loki"},
					"query": "label_values(host)"
				}
			]
		},
		"panels": [
			{
				"id": 1,
				"type": "timeseries",
				"title": "Mixed Single Target DS",
				"datasource": {"type": "datasource", "uid": "-- Mixed --"},
				"gridPos": {"x": 0, "y": 0, "w": 12, "h": 8},
				"targets": [
					{"refId": "A", "datasource": {"uid": "${prom}"}, "expr": "up"}
				]
			},
			{
				"id": 2,
				"type": "timeseries",
				"title": "Mixed Multi Target DS",
				"datasource": "-- mixed --",
				"gridPos": {"x": 12, "y": 0, "w": 12, "h": 8},
				"targets": [
					{"refId": "A", "datasource": {"uid": "$prom"}, "expr": "up"},
					{"refId": "B", "datasource": {"uid": "${loki}"}, "expr": "count_over_time({job=\"syslog\"}[5m])"}
				]
			},
			{
				"id": 3,
				"type": "stat",
				"title": "Grafana Builtin Sentinel",
				"datasource": {"type": "grafana", "uid": "-- Grafana --"},
				"gridPos": {"x": 0, "y": 8, "w": 8, "h": 4},
				"targets": [
					{"refId": "A", "datasource": "grafana", "expr": "up"}
				]
			},
			{
				"id": 4,
				"type": "stat",
				"title": "Non-DS Loki Plain Var",
				"datasource": "$loki",
				"gridPos": {"x": 8, "y": 8, "w": 8, "h": 4},
				"targets": [
					{"refId": "A", "expr": "{job=\"routeros\"}"}
				]
			},
			{
				"id": 5,
				"type": "stat",
				"title": "Non-DS Loki Braced Var",
				"datasource": {"uid": "${loki}"},
				"gridPos": {"x": 16, "y": 8, "w": 8, "h": 4},
				"targets": [
					{"refId": "A", "expr": "{job=\"routeros\"}"}
				]
			}
		]
	}`

	res, err := ImportDashboardJSON([]byte(payload), ImportOptions{})
	if err != nil {
		t.Fatalf("import failed: %v", err)
	}
	if err := res.Dashboard.Validate(); err != nil {
		t.Fatalf("Validate() failed: %v", err)
	}

	// 1. Foreign datasource variable current.value must be cleared.
	vars := make(map[string]domain.DashboardVariable, len(res.Dashboard.Spec.Variables))
	for _, v := range res.Dashboard.Spec.Variables {
		vars[v.Name] = v
	}
	if vars["prom"].DefaultValue != "" {
		t.Fatalf("prom.DefaultValue = %q, want empty", vars["prom"].DefaultValue)
	}
	if vars["loki"].DefaultValue != "" {
		t.Fatalf("loki.DefaultValue = %q, want empty", vars["loki"].DefaultValue)
	}
	if vars["host"].DatasourceKind != domain.DatasourceKindLogs {
		t.Fatalf("host.DatasourceKind = %q, want logs (resolved from $loki)", vars["host"].DatasourceKind)
	}

	// 2. Panel datasource sentinel fallbacks and target kind classification.
	panels := res.Dashboard.Spec.Panels
	if len(panels) != 5 {
		t.Fatalf("len(panels) = %d, want 5", len(panels))
	}
	if panels[0].DatasourceUID != "$prom" {
		t.Fatalf("panel 1 (-- Mixed --) DatasourceUID = %q, want $prom", panels[0].DatasourceUID)
	}
	if panels[1].DatasourceUID != "$prom" {
		t.Fatalf("panel 2 (mixed multi-target) DatasourceUID = %q, want $prom", panels[1].DatasourceUID)
	}
	if panels[1].Targets[0].Kind != domain.PanelTargetKindMetrics || panels[1].Targets[1].Kind != domain.PanelTargetKindLogs {
		t.Fatalf("panel 2 target kinds = [%q, %q], want [metrics, logs]", panels[1].Targets[0].Kind, panels[1].Targets[1].Kind)
	}
	if !hasWarning(res.Warnings, "mixed_target_datasources") {
		t.Fatalf("expected mixed_target_datasources warning, got %+v", res.Warnings)
	}
	if panels[2].DatasourceUID != "" {
		t.Fatalf("panel 3 (-- Grafana -- / grafana) DatasourceUID = %q, want empty", panels[2].DatasourceUID)
	}
	if panels[3].DatasourceUID != "$loki" || panels[3].Targets[0].Kind != domain.PanelTargetKindLogs {
		t.Fatalf("panel 4 ($loki) got ds=%q kind=%q, want $loki/logs", panels[3].DatasourceUID, panels[3].Targets[0].Kind)
	}
	if panels[4].DatasourceUID != "$loki" || panels[4].Targets[0].Kind != domain.PanelTargetKindLogs {
		t.Fatalf("panel 5 (${loki}) got ds=%q kind=%q, want $loki/logs", panels[4].DatasourceUID, panels[4].Targets[0].Kind)
	}
}

func TestGrafanaImport_MultiCollapsedRowsZeroGap(t *testing.T) {
	// Simulates Grafana's pre-collapse absolute gridPos.y coordinates across two collapsed rows:
	// Row 1 at y=0 (child at y=1, h=8), Row 2 at y=1 (child at y=10, h=6), Panel 3 at y=2 (h=4).
	payload := `{
		"schemaVersion": 40,
		"uid": "multi-collapsed-rows",
		"title": "Multi Collapsed Rows",
		"panels": [
			{
				"id": 1,
				"type": "row",
				"title": "Row 1",
				"collapsed": true,
				"gridPos": {"x": 0, "y": 0, "w": 24, "h": 1},
				"panels": [
					{
						"id": 11,
						"type": "timeseries",
						"title": "Row 1 Child",
						"gridPos": {"x": 0, "y": 1, "w": 24, "h": 8},
						"targets": [{"refId": "A", "expr": "up"}]
					}
				]
			},
			{
				"id": 2,
				"type": "row",
				"title": "Row 2",
				"collapsed": true,
				"gridPos": {"x": 0, "y": 1, "w": 24, "h": 1},
				"panels": [
					{
						"id": 21,
						"type": "timeseries",
						"title": "Row 2 Child",
						"gridPos": {"x": 0, "y": 10, "w": 24, "h": 6},
						"targets": [{"refId": "A", "expr": "up"}]
					}
				]
			},
			{
				"id": 3,
				"type": "stat",
				"title": "Trailing Panel",
				"gridPos": {"x": 0, "y": 2, "w": 12, "h": 4},
				"targets": [{"refId": "A", "expr": "up"}]
			}
		]
	}`

	res, err := ImportDashboardJSON([]byte(payload), ImportOptions{})
	if err != nil {
		t.Fatalf("multi collapsed row import failed: %v", err)
	}
	if err := res.Dashboard.Validate(); err != nil {
		t.Fatalf("Validate() failed: %v", err)
	}
	if len(res.Dashboard.Spec.Panels) != 5 {
		t.Fatalf("len(Panels) = %d, want 5", len(res.Dashboard.Spec.Panels))
	}

	wantY := []int{0, 1, 9, 10, 16}
	for i, want := range wantY {
		got := res.Dashboard.Spec.Panels[i].GridPos.Y
		if got != want {
			t.Fatalf("panel[%d] (%s) GridPos.Y = %d, want %d (no blank vertical gaps)",
				i, res.Dashboard.Spec.Panels[i].Title, got, want)
		}
	}
}

func TestGrafanaImport_NestingDepthCapAndNonRowPanelsIgnored(t *testing.T) {
	// Build 11 levels of nested rows (depths 0..10) with a leaf stat panel at depth 11
	// referencing ${DS_TOO_DEEP}, plus a top-level non-row panel carrying a bogus nested
	// panels[] array referencing ${DS_PHANTOM}.
	leaf := map[string]any{
		"id":         999,
		"type":       "stat",
		"title":      "Too Deep Leaf",
		"datasource": "${DS_TOO_DEEP}",
		"gridPos":    map[string]any{"x": 0, "y": 0, "w": 12, "h": 4},
		"targets":    []map[string]any{{"refId": "A", "expr": "up"}},
	}
	node := leaf
	for depth := 10; depth >= 0; depth-- {
		node = map[string]any{
			"id":        depth + 1,
			"type":      "row",
			"title":     fmt.Sprintf("Row Depth %d", depth),
			"collapsed": true,
			"gridPos":   map[string]any{"x": 0, "y": 0, "w": 24, "h": 1},
			"panels":    []any{node},
		}
	}

	nonRowWithBogusChildren := map[string]any{
		"id":      500,
		"type":    "stat",
		"title":   "Non-Row Panel",
		"gridPos": map[string]any{"x": 0, "y": 1, "w": 12, "h": 4},
		"targets": []map[string]any{{"refId": "A", "expr": "up"}},
		"panels": []any{
			map[string]any{
				"id":         501,
				"type":       "stat",
				"title":      "Phantom Nested Child",
				"datasource": "${DS_PHANTOM}",
				"gridPos":    map[string]any{"x": 0, "y": 0, "w": 12, "h": 4},
				"targets":    []map[string]any{{"refId": "A", "expr": "up"}},
			},
		},
	}

	raw, err := json.Marshal(map[string]any{
		"schemaVersion": 40,
		"uid":           "depth-cap-test",
		"title":         "Depth Cap Test",
		"panels":        []any{node, nonRowWithBogusChildren},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	res, err := ImportDashboardJSON(raw, ImportOptions{})
	if err != nil {
		t.Fatalf("import failed: %v", err)
	}
	if err := res.Dashboard.Validate(); err != nil {
		t.Fatalf("Validate() failed: %v", err)
	}
	if !hasWarning(res.Warnings, "panel_nesting_depth_exceeded") {
		t.Fatalf("expected panel_nesting_depth_exceeded warning, got %+v", res.Warnings)
	}
	// Rows at depths 0..8 (9 rows) + 1 top-level non-row stat panel = 10 panels; leaf at depth 11 truncated.
	if res.Summary.RowsImported != grafanaMaxPanelNestingDepth+1 {
		t.Fatalf("RowsImported = %d, want %d", res.Summary.RowsImported, grafanaMaxPanelNestingDepth+1)
	}
	if res.Summary.PanelsImported != 1 {
		t.Fatalf("PanelsImported = %d, want 1", res.Summary.PanelsImported)
	}
	// Neither DS_TOO_DEEP (beyond depth cap) nor DS_PHANTOM (inside non-row p.Panels) may be synthesized.
	for _, v := range res.Dashboard.Spec.Variables {
		if v.Name == "DS_TOO_DEEP" || v.Name == "DS_PHANTOM" {
			t.Fatalf("unexpected synthesized variable %q", v.Name)
		}
	}
}
