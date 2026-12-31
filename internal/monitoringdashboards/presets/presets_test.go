package presets

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/lollinoo/theia/internal/domain"
)

type stubDashboardRepo struct {
	synced []domain.MonitoringDashboard
	err    error
}

func (s *stubDashboardRepo) List(context.Context, domain.DashboardListFilter) ([]domain.DashboardSummary, []string, error) {
	return nil, nil, nil
}
func (s *stubDashboardRepo) GetByID(context.Context, string) (*domain.MonitoringDashboard, error) {
	return nil, domain.ErrMonitoringDashboardNotFound
}
func (s *stubDashboardRepo) GetByUID(context.Context, string) (*domain.MonitoringDashboard, error) {
	return nil, domain.ErrMonitoringDashboardNotFound
}
func (s *stubDashboardRepo) Create(context.Context, *domain.MonitoringDashboard) (*domain.MonitoringDashboard, error) {
	return nil, nil
}
func (s *stubDashboardRepo) Update(context.Context, string, *domain.MonitoringDashboard) (*domain.MonitoringDashboard, error) {
	return nil, nil
}
func (s *stubDashboardRepo) Delete(context.Context, string) error {
	return nil
}
func (s *stubDashboardRepo) SyncBuiltinDashboards(_ context.Context, builtins []domain.MonitoringDashboard) error {
	if s.err != nil {
		return s.err
	}
	s.synced = append([]domain.MonitoringDashboard(nil), builtins...)
	return nil
}

func loadPresetMap(t *testing.T) map[string]domain.MonitoringDashboard {
	t.Helper()
	dashboards, err := BuiltinDashboards()
	if err != nil {
		t.Fatalf("BuiltinDashboards() failed: %v", err)
	}
	byUID := make(map[string]domain.MonitoringDashboard, len(dashboards))
	for _, d := range dashboards {
		byUID[d.UID] = d
	}
	return byUID
}

func countRowsAndDataPanels(d domain.MonitoringDashboard) (rows, data int, types map[string]int) {
	types = make(map[string]int)
	for _, p := range d.Spec.Panels {
		if p.Type == domain.DashboardPanelTypeRow {
			rows++
		} else {
			data++
			types[string(p.Type)]++
		}
	}
	return rows, data, types
}

func TestBuiltinDashboards_MetadataValidationAndCounts(t *testing.T) {
	dashboards, err := BuiltinDashboards()
	if err != nil {
		t.Fatalf("BuiltinDashboards() error: %v", err)
	}
	if len(dashboards) != 4 {
		t.Fatalf("expected 4 builtin dashboards, got %d", len(dashboards))
	}

	expected := map[string]struct {
		title       string
		reqPerm     string
		rows        int
		dataPanels  int
	}{
		domain.BuiltinDashboardUIDDeviceOperations: {
			title:      "Device / MikroTik Operations",
			reqPerm:    "",
			rows:       5,
			dataPanels: 18,
		},
		domain.BuiltinDashboardUIDDeviceLogs: {
			title:      "Device Logs",
			reqPerm:    "",
			rows:       3,
			dataPanels: 6,
		},
		domain.BuiltinDashboardUIDTheiaMetrics: {
			title:      "Theia Metrics",
			reqPerm:    domain.PermissionMonitoringSystemRead,
			rows:       12,
			dataPanels: 65,
		},
		domain.BuiltinDashboardUIDFleetOverview: {
			title:      "Network Fleet Overview",
			reqPerm:    "",
			rows:       4,
			dataPanels: 12,
		},
	}

	for _, d := range dashboards {
		exp, ok := expected[d.UID]
		if !ok {
			t.Fatalf("unexpected builtin dashboard UID %q", d.UID)
		}
		if d.ID != d.UID {
			t.Errorf("%s: expected deterministic ID == UID (%q), got %q", d.UID, d.UID, d.ID)
		}
		if d.Title != exp.title {
			t.Errorf("%s: expected title %q, got %q", d.UID, exp.title, d.Title)
		}
		if d.Folder != "Built-in" {
			t.Errorf("%s: expected folder %q, got %q", d.UID, "Built-in", d.Folder)
		}
		if !d.IsBuiltin {
			t.Errorf("%s: expected is_builtin=true", d.UID)
		}
		if d.BuiltinVersion < 1 {
			t.Errorf("%s: expected builtin_version >= 1, got %d", d.UID, d.BuiltinVersion)
		}
		if d.SchemaVersion != domain.DashboardCurrentSchemaVersion {
			t.Errorf("%s: expected schema_version=%d, got %d", d.UID, domain.DashboardCurrentSchemaVersion, d.SchemaVersion)
		}
		if d.RequiredPermission != exp.reqPerm {
			t.Errorf("%s: expected required_permission %q, got %q", d.UID, exp.reqPerm, d.RequiredPermission)
		}
		if err := d.Validate(); err != nil {
			t.Errorf("%s: Validate() failed: %v", d.UID, err)
		}

		rows, data, _ := countRowsAndDataPanels(d)
		if rows != exp.rows || data != exp.dataPanels {
			t.Errorf("%s: expected %d rows and %d data panels, got %d rows and %d data panels",
				d.UID, exp.rows, exp.dataPanels, rows, data)
		}
		if d.PanelCount() != exp.dataPanels {
			t.Errorf("%s: PanelCount()=%d, want %d", d.UID, d.PanelCount(), exp.dataPanels)
		}

		for _, v := range d.Spec.Variables {
			if v.DefaultValue == "$__all" {
				t.Errorf("%s: variable %q must not use legacy \"$__all\" sentinel; use \"__all__\"", d.UID, v.Name)
			}
			if v.IncludeAll && v.DefaultValue != "" && v.DefaultValue != "__all__" {
				t.Errorf("%s: include_all variable %q has unexpected default_value %q", d.UID, v.Name, v.DefaultValue)
			}
		}
	}
}

func TestEnsureBuiltinDashboards(t *testing.T) {
	if err := EnsureBuiltinDashboards(context.Background(), nil); err == nil {
		t.Fatal("expected error when repo is nil")
	}

	repo := &stubDashboardRepo{}
	if err := EnsureBuiltinDashboards(context.Background(), repo); err != nil {
		t.Fatalf("EnsureBuiltinDashboards() failed: %v", err)
	}
	if len(repo.synced) != 4 {
		t.Fatalf("expected 4 synced dashboards, got %d", len(repo.synced))
	}
}

func TestDeviceOperationsPreset_CanonicalMapping(t *testing.T) {
	d := loadPresetMap(t)[domain.BuiltinDashboardUIDDeviceOperations]

	for _, v := range d.Spec.Variables {
		if v.Name == "vendor" {
			t.Errorf("device_operations preset must not include unused vendor variable")
		}
	}

	panelByID := make(map[string]domain.DashboardPanel, len(d.Spec.Panels))
	for _, p := range d.Spec.Panels {
		panelByID[p.ID] = p
	}

	// Verify PPPoE Download uses TX and Upload uses RX.
	if !strings.Contains(panelByID["116"].Targets[0].Expr, "theia_interface_tx_bytes_total") {
		t.Errorf("PPPoE Download (116) must query theia_interface_tx_bytes_total, got %q", panelByID["116"].Targets[0].Expr)
	}
	if !strings.Contains(panelByID["117"].Targets[0].Expr, "theia_interface_rx_bytes_total") {
		t.Errorf("PPPoE Upload (117) must query theia_interface_rx_bytes_total, got %q", panelByID["117"].Targets[0].Expr)
	}

	// Verify RFC 2863 codes 1..7 are all mapped on Ethernet Port Status state-timeline.
	mappedCodes := make(map[string]bool)
	for _, m := range panelByID["119"].Options.ValueMappings {
		if m.Type == "value" {
			mappedCodes[m.Match] = true
		}
	}
	for _, code := range []string{"1", "2", "3", "4", "5", "6", "7"} {
		if !mappedCodes[code] {
			t.Errorf("panel 119 missing RFC 2863 value mapping for code %s", code)
		}
	}

	// Verify Negotiated Ethernet Capacity uses instant table with speed_bps / 1e6.
	p120 := panelByID["120"]
	if !p120.Targets[0].Instant || p120.Targets[0].Format != "table" || !strings.Contains(p120.Targets[0].Expr, "theia_interface_speed_bps") {
		t.Errorf("panel 120 must be instant table querying theia_interface_speed_bps, got %+v", p120.Targets[0])
	}

	// Verify FCS Errors uses bar draw style.
	if panelByID["122"].Options.DrawStyle != "bars" {
		t.Errorf("panel 122 expected draw_style=bars, got %q", panelByID["122"].Options.DrawStyle)
	}
}

func TestDeviceLogsPreset_StructuredQueriesAndVariables(t *testing.T) {
	d := loadPresetMap(t)[domain.BuiltinDashboardUIDDeviceLogs]

	varByName := make(map[string]domain.DashboardVariable, len(d.Spec.Variables))
	for _, v := range d.Spec.Variables {
		varByName[v.Name] = v
	}
	if len(varByName["topics"].Options) != 19 {
		t.Errorf("expected 19 RouterOS topics, got %d", len(varByName["topics"].Options))
	}
	if varByName["exclude"].DefaultValue != "" {
		t.Errorf("exclude variable must default to empty string (no sentinel), got %q", varByName["exclude"].DefaultValue)
	}
	if varByName["smooth"].DefaultValue != "5m" {
		t.Errorf("smooth variable expected default 5m, got %q", varByName["smooth"].DefaultValue)
	}

	panelByID := make(map[string]domain.DashboardPanel, len(d.Spec.Panels))
	for _, p := range d.Spec.Panels {
		panelByID[p.ID] = p
	}
	if panelByID["201"].Targets[0].LogQuery.Mode != "count" {
		t.Errorf("panel 201 expected log_query.mode=count")
	}
	if !reflect.DeepEqual(panelByID["202"].Targets[0].LogQuery.Severities, []string{"critical", "error"}) {
		t.Errorf("panel 202 expected severities=[critical error], got %v", panelByID["202"].Targets[0].LogQuery.Severities)
	}
	if !reflect.DeepEqual(panelByID["203"].Targets[0].LogQuery.Severities, []string{"warning"}) {
		t.Errorf("panel 203 expected severities=[warning], got %v", panelByID["203"].Targets[0].LogQuery.Severities)
	}
	if panelByID["205"].Options.Stacking != "normal" || panelByID["205"].Targets[0].LogQuery.Mode != "histogram" || panelByID["205"].Targets[0].LogQuery.GroupBy != "topic" {
		t.Errorf("panel 205 expected stacked histogram grouped by topic")
	}
	if panelByID["206"].Targets[0].LogQuery.Mode != "top_stats" || panelByID["206"].Targets[0].LogQuery.Limit != 10 {
		t.Errorf("panel 206 expected top_stats with limit 10")
	}
	if panelByID["208"].Targets[0].LogQuery.Mode != "stream" || panelByID["208"].Options.LogsOptions == nil || panelByID["208"].Options.LogsOptions.SortOrder != "desc" {
		t.Errorf("panel 208 expected stream with sort_order=desc")
	}
	for _, id := range []string{"201", "202", "203", "205", "206", "208"} {
		if !reflect.DeepEqual(panelByID[id].Targets[0].LogQuery.Topics, []string{"$topics"}) {
			t.Errorf("panel %s expected log_query.topics=[\"$topics\"], got %v", id, panelByID[id].Targets[0].LogQuery.Topics)
		}
	}
}

func TestFleetOverviewPreset_RollupsAndDrilldowns(t *testing.T) {
	d := loadPresetMap(t)[domain.BuiltinDashboardUIDFleetOverview]

	var hasFleetRollup, hasAreaRollup, hasDeviceDrilldown, hasLogsDrilldown bool
	for _, p := range d.Spec.Panels {
		for _, tgt := range p.Targets {
			if strings.Contains(tgt.Expr, "theia_fleet_") {
				hasFleetRollup = true
			}
			if strings.Contains(tgt.Expr, "theia_area_") {
				hasAreaRollup = true
			}
		}
		if p.Drilldown != nil {
			switch p.Drilldown.TargetDashboardUID {
			case domain.BuiltinDashboardUIDDeviceOperations:
				hasDeviceDrilldown = true
			case domain.BuiltinDashboardUIDDeviceLogs:
				hasLogsDrilldown = true
			}
		}
	}

	if !hasFleetRollup || !hasAreaRollup {
		t.Errorf("fleet overview must reference both theia_fleet_* (%v) and theia_area_* (%v) rollup metrics", hasFleetRollup, hasAreaRollup)
	}
	if !hasDeviceDrilldown || !hasLogsDrilldown {
		t.Errorf("fleet overview must include drilldowns to device-operations (%v) and device-logs (%v)", hasDeviceDrilldown, hasLogsDrilldown)
	}
}

func TestTheiaMetricsPreset_SpecialPanels(t *testing.T) {
	d := loadPresetMap(t)[domain.BuiltinDashboardUIDTheiaMetrics]

	if len(d.Spec.Variables) != 10 {
		t.Errorf("expected 10 variables (datasource + 9 chained query vars), got %d", len(d.Spec.Variables))
	}

	panelByID := make(map[string]domain.DashboardPanel, len(d.Spec.Panels))
	for _, p := range d.Spec.Panels {
		panelByID[p.ID] = p
	}

	// Row 20: 9 dual-Y-axis panels (11..19).
	for _, id := range []string{"11", "12", "13", "14", "15", "16", "17", "18", "19"} {
		p := panelByID[id]
		hasRightTarget := false
		for _, tgt := range p.Targets {
			if tgt.AxisSide == "right" {
				hasRightTarget = true
			}
		}
		if !hasRightTarget || p.Options.RightYAxis == nil {
			t.Errorf("panel %s must configure right-axis target and right_y_axis", id)
		}
	}

	// Row 64: 5 instant table panels (23, 24, 25, 73, 74) with seriesToRows + organize + sortBy.
	for _, id := range []string{"23", "24", "25", "73", "74"} {
		p := panelByID[id]
		if !p.Targets[0].Instant || p.Targets[0].Format != "table" {
			t.Errorf("panel %s must be instant table", id)
		}
		transIDs := make(map[string]bool)
		for _, tr := range p.Options.Transformations {
			transIDs[tr.ID] = true
		}
		for _, req := range []string{"seriesToRows", "organize", "sortBy"} {
			if !transIDs[req] {
				t.Errorf("table panel %s missing transformation %q", id, req)
			}
		}
	}

	// P34 exponential heatmap.
	p34 := panelByID["34"]
	if p34.Type != domain.DashboardPanelTypeHeatmap || p34.Options.HeatmapScale == nil || p34.Options.HeatmapScale.Scale != "exponential" {
		t.Errorf("panel 34 must be exponential heatmap")
	}

	// P10 barchart.
	if panelByID["10"].Type != domain.DashboardPanelTypeBarChart {
		t.Errorf("panel 10 must be barchart")
	}

	// P65 inverted UP/DOWN thresholds.
	p65 := panelByID["65"]
	if p65.Options.Thresholds == nil || len(p65.Options.Thresholds.Steps) != 2 ||
		p65.Options.Thresholds.Steps[0].Color != "red" || p65.Options.Thresholds.Steps[1].Color != "green" {
		t.Errorf("panel 65 must preserve inverted red(0)/green(1) thresholds")
	}

	// P9 & P54 normalized numeric range (> 0) mapping.
	for _, id := range []string{"9", "54"} {
		hasRange := false
		for _, m := range panelByID[id].Options.ValueMappings {
			if m.Type == "range" && m.From != nil && *m.From > 0 {
				hasRange = true
			}
		}
		if !hasRange {
			t.Errorf("panel %s must normalize '> 0' to a numeric range mapping", id)
		}
	}
}

type grafanaDashboardRef struct {
	Panels []struct {
		ID      int    `json:"id"`
		Type    string `json:"type"`
		Title   string `json:"title"`
		Targets []struct {
			Expr string `json:"expr"`
		} `json:"targets"`
	} `json:"panels"`
}

func readGrafanaRef(t *testing.T, relPath string) grafanaDashboardRef {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", relPath))
	if err != nil {
		t.Fatalf("read reference grafana json %s: %v", relPath, err)
	}
	var ref grafanaDashboardRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatalf("unmarshal reference grafana json %s: %v", relPath, err)
	}
	return ref
}

func countGrafanaRef(ref grafanaDashboardRef) (rows, data int, types map[string]int) {
	types = make(map[string]int)
	for _, p := range ref.Panels {
		if p.Type == "row" {
			rows++
		} else {
			data++
			types[p.Type]++
		}
	}
	return rows, data, types
}

var theiaMetricNamePattern = regexp.MustCompile(`\b(theia_[a-z0-9_]+|go_[a-z0-9_]+|process_[a-z0-9_]+|scrape_duration_seconds|up)\s*\{`)

func extractMetricNames(exprs []string) []string {
	seen := make(map[string]struct{})
	for _, expr := range exprs {
		matches := theiaMetricNamePattern.FindAllStringSubmatch(expr, -1)
		for _, m := range matches {
			seen[m[1]] = struct{}{}
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestPresets_ParityAgainstReferenceGrafanaJSONs(t *testing.T) {
	presets := loadPresetMap(t)

	pairs := []struct {
		uid     string
		refPath string
	}{
		{domain.BuiltinDashboardUIDDeviceOperations, "grafana/mikrotik-metrics/mikrotik-graphs.json"},
		{domain.BuiltinDashboardUIDDeviceLogs, "grafana/mikrotik-metrics/mikrotik-logs.json"},
		{domain.BuiltinDashboardUIDTheiaMetrics, "grafana/theia-metrics/dashboard.json"},
	}

	for _, pair := range pairs {
		ref := readGrafanaRef(t, pair.refPath)
		refRows, refData, refTypes := countGrafanaRef(ref)
		gotRows, gotData, gotTypes := countRowsAndDataPanels(presets[pair.uid])

		if gotRows != refRows || gotData != refData {
			t.Errorf("%s vs %s: rows/data mismatch: got (%d, %d), want (%d, %d)",
				pair.uid, pair.refPath, gotRows, gotData, refRows, refData)
		}
		if !reflect.DeepEqual(gotTypes, refTypes) {
			t.Errorf("%s vs %s: panel types mismatch: got %v, want %v",
				pair.uid, pair.refPath, gotTypes, refTypes)
		}
	}

	// Verify all 48 unique metric names in grafana/theia-metrics/dashboard.json match 1:1.
	theiaRef := readGrafanaRef(t, "grafana/theia-metrics/dashboard.json")
	var refExprs []string
	for _, p := range theiaRef.Panels {
		for _, tgt := range p.Targets {
			refExprs = append(refExprs, tgt.Expr)
		}
	}
	var gotExprs []string
	for _, p := range presets[domain.BuiltinDashboardUIDTheiaMetrics].Spec.Panels {
		for _, tgt := range p.Targets {
			gotExprs = append(gotExprs, tgt.Expr)
		}
	}

	refMetrics := extractMetricNames(refExprs)
	gotMetrics := extractMetricNames(gotExprs)

	if len(refMetrics) != 48 {
		t.Fatalf("expected 48 unique metrics in reference theia-metrics dashboard, extracted %d: %v", len(refMetrics), refMetrics)
	}
	if !reflect.DeepEqual(gotMetrics, refMetrics) {
		t.Fatalf("theia-metrics preset metric parity mismatch:\ngot  (%d): %v\nwant (%d): %v",
			len(gotMetrics), gotMetrics, len(refMetrics), refMetrics)
	}
}
