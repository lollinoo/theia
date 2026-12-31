package domain

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func intPtr(v int) *int             { return &v }
func float64Ptr(v float64) *float64 { return &v }
func boolPtr(v bool) *bool          { return &v }

func validCustomDashboard() MonitoringDashboard {
	return MonitoringDashboard{
		UID:         "ops-overview",
		Title:       "Operations Overview",
		Description: "Primary NOC view",
		Folder:      "Custom",
		Tags:        []string{"noc", "core"},
		Spec: DashboardSpec{
			Variables: []DashboardVariable{
				{
					Name:           "device_id",
					Label:          "Device",
					Type:           DashboardVariableTypeTopology,
					TopologySource: "device",
					IncludeAll:     true,
				},
			},
			Panels: []DashboardPanel{
				{
					ID:      "row-1",
					Type:    DashboardPanelTypeRow,
					Title:   "Overview",
					GridPos: PanelGridPos{X: 0, Y: 0, W: 24, H: 1},
				},
				{
					ID:      "panel-cpu",
					Type:    DashboardPanelTypeTimeSeries,
					Title:   "CPU Utilization",
					GridPos: PanelGridPos{X: 0, Y: 1, W: 12, H: 8},
					Targets: []PanelTarget{
						{
							RefID: "A",
							Kind:  PanelTargetKindMetrics,
							Expr:  `theia_device_cpu_utilization_percent{device_id="$device_id"}`,
						},
					},
				},
			},
		},
	}
}

func TestMonitoringDashboard_ValidateNormalizationAndSummary(t *testing.T) {
	createdBy := "user-1"
	d := MonitoringDashboard{
		ID:                 "  dash-1  ",
		UID:                "  My_Custom-Dash  ",
		Title:              "  Edge Health  ",
		Description:        "  Summary view  ",
		Folder:             "   ",
		Tags:               []string{" NOC ", "mikrotik", "noc", "", "  "},
		RequiredPermission: "  monitoring:read  ",
		CreatedBy:          &createdBy,
		Spec: DashboardSpec{
			Panels: []DashboardPanel{
				{
					ID:      " row-1 ",
					Type:    " ROW ",
					Title:   " Section ",
					GridPos: PanelGridPos{X: 0, Y: 0, W: 24, H: 1},
				},
				{
					ID:      " p-1 ",
					Type:    " TimeSeries ",
					Title:   " Traffic ",
					GridPos: PanelGridPos{X: 0, Y: 1, W: 24, H: 8},
					Targets: []PanelTarget{
						{
							RefID:    " A ",
							Kind:     " METRICS ",
							Expr:     " rate(theia_interface_rx_bytes_total[5m]) * 8 ",
							AxisSide: " LEFT ",
							Format:   " TIME_SERIES ",
						},
					},
				},
			},
		},
	}

	if err := d.Validate(); err != nil {
		t.Fatalf("Validate() unexpected error: %v", err)
	}

	if d.ID != "dash-1" || d.UID != "my_custom-dash" || d.Title != "Edge Health" {
		t.Fatalf("unexpected normalized metadata: id=%q uid=%q title=%q", d.ID, d.UID, d.Title)
	}
	if d.Folder != DashboardDefaultFolder {
		t.Fatalf("Folder = %q, want %q", d.Folder, DashboardDefaultFolder)
	}
	if d.SchemaVersion != DashboardCurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", d.SchemaVersion, DashboardCurrentSchemaVersion)
	}
	if d.RequiredPermission != PermissionMonitoringRead {
		t.Fatalf("RequiredPermission = %q, want %q", d.RequiredPermission, PermissionMonitoringRead)
	}
	if len(d.Tags) != 2 || d.Tags[0] != "noc" || d.Tags[1] != "mikrotik" {
		t.Fatalf("Tags = %v, want [noc mikrotik]", d.Tags)
	}
	if d.Spec.TimeRange.From != DashboardDefaultTimeFrom || d.Spec.TimeRange.To != DashboardDefaultTimeTo {
		t.Fatalf("TimeRange = %+v, want default now-1h..now", d.Spec.TimeRange)
	}
	if d.Spec.Timezone != DashboardDefaultTimezone {
		t.Fatalf("Timezone = %q, want %q", d.Spec.Timezone, DashboardDefaultTimezone)
	}
	if d.Spec.Variables == nil {
		t.Fatalf("expected non-nil Spec.Variables")
	}
	if d.PanelCount() != 1 {
		t.Fatalf("PanelCount() = %d, want 1 (excluding row)", d.PanelCount())
	}

	summary := d.Summary()
	if summary.PanelCount != 1 || summary.UID != d.UID || summary.CreatedBy == nil || *summary.CreatedBy != "user-1" {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	// Mutating summary tags/pointer must not mutate original dashboard.
	summary.Tags[0] = "mutated"
	*summary.CreatedBy = "other"
	if d.Tags[0] != "noc" || *d.CreatedBy != "user-1" {
		t.Fatalf("Summary() did not deep-copy Tags/CreatedBy")
	}

	// Verify canonical JSON keys.
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("json.Marshal(d): %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	for _, key := range []string{"id", "uid", "title", "folder", "tags", "is_builtin", "builtin_version", "schema_version", "spec"} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("missing canonical JSON key %q in %s", key, string(raw))
		}
	}
	if _, legacy := payload["is_preset"]; legacy {
		t.Fatalf("unexpected legacy key is_preset in JSON")
	}
}

func TestMonitoringDashboard_ValidateBuiltinAndUIDRules(t *testing.T) {
	t.Run("valid builtin", func(t *testing.T) {
		d := validCustomDashboard()
		d.IsBuiltin = true
		d.BuiltinVersion = 1
		d.UID = BuiltinDashboardUIDTheiaMetrics
		d.RequiredPermission = PermissionMonitoringSystemRead
		if err := d.Validate(); err != nil {
			t.Fatalf("valid builtin rejected: %v", err)
		}
	})

	t.Run("builtin requires builtin- prefix", func(t *testing.T) {
		d := validCustomDashboard()
		d.IsBuiltin = true
		d.BuiltinVersion = 1
		d.UID = "custom-uid"
		if err := d.Validate(); err == nil {
			t.Fatalf("expected error for builtin without builtin- prefix")
		}
	})

	t.Run("builtin requires uid", func(t *testing.T) {
		d := validCustomDashboard()
		d.IsBuiltin = true
		d.BuiltinVersion = 1
		d.UID = ""
		if err := d.Validate(); err == nil {
			t.Fatalf("expected error for builtin with empty uid")
		}
	})

	t.Run("builtin requires builtin_version >= 1", func(t *testing.T) {
		d := validCustomDashboard()
		d.IsBuiltin = true
		d.BuiltinVersion = 0
		d.UID = BuiltinDashboardUIDFleetOverview
		if err := d.Validate(); err == nil {
			t.Fatalf("expected error for builtin with version 0")
		}
	})

	t.Run("non-builtin rejects builtin- prefix", func(t *testing.T) {
		d := validCustomDashboard()
		d.UID = "builtin-spoofed"
		if err := d.Validate(); err == nil {
			t.Fatalf("expected error for non-builtin using builtin- prefix")
		}
	})

	t.Run("non-builtin rejects reserved presets and import uids", func(t *testing.T) {
		for _, reserved := range []string{"presets", "Presets", " presets ", "import", "Import", " import "} {
			d := validCustomDashboard()
			d.UID = reserved
			if err := d.Validate(); err == nil {
				t.Fatalf("expected error for reserved custom uid %q", reserved)
			}
		}
	})

	t.Run("IsReservedCustomDashboardUID helper", func(t *testing.T) {
		for _, reserved := range []string{"builtin-foo", "BUILTIN-bar", " builtin-x ", "presets", "PRESETS", "import", " Import "} {
			if !IsReservedCustomDashboardUID(reserved) {
				t.Fatalf("IsReservedCustomDashboardUID(%q) = false, want true", reserved)
			}
		}
		for _, allowed := range []string{"", "ops-overview", "my-import-dash", "presets-copy", "custom-builtin"} {
			if IsReservedCustomDashboardUID(allowed) {
				t.Fatalf("IsReservedCustomDashboardUID(%q) = true, want false", allowed)
			}
		}
	})

	t.Run("non-builtin rejects non-zero builtin_version", func(t *testing.T) {
		d := validCustomDashboard()
		d.BuiltinVersion = 1
		if err := d.Validate(); err == nil {
			t.Fatalf("expected error for non-builtin with builtin_version=1")
		}
	})

	t.Run("non-builtin allows empty uid for server generation", func(t *testing.T) {
		d := validCustomDashboard()
		d.UID = ""
		if err := d.Validate(); err != nil {
			t.Fatalf("unexpected error for empty custom uid: %v", err)
		}
	})

	t.Run("invalid uid syntax rejected", func(t *testing.T) {
		for _, bad := range []string{"-leading-dash", "has space", "bad/slash", strings.Repeat("a", DashboardMaxUIDLength+1)} {
			d := validCustomDashboard()
			d.UID = bad
			if err := d.Validate(); err == nil {
				t.Fatalf("expected error for invalid uid %q", bad)
			}
		}
	})
}

func TestMonitoringDashboard_ValidateMetadataAndPermissionCaps(t *testing.T) {
	var nilDash *MonitoringDashboard
	if err := nilDash.Validate(); err == nil {
		t.Fatalf("expected error for nil dashboard")
	}

	cases := []struct {
		name   string
		mutate func(*MonitoringDashboard)
	}{
		{"empty title", func(d *MonitoringDashboard) { d.Title = "  " }},
		{"title too long", func(d *MonitoringDashboard) { d.Title = strings.Repeat("a", DashboardMaxTitleLength+1) }},
		{"title control char", func(d *MonitoringDashboard) { d.Title = "bad\ntitle" }},
		{"description too long", func(d *MonitoringDashboard) { d.Description = strings.Repeat("x", DashboardMaxDescriptionLength+1) }},
		{"description nul", func(d *MonitoringDashboard) { d.Description = "bad\x00desc" }},
		{"folder too long", func(d *MonitoringDashboard) { d.Folder = strings.Repeat("f", DashboardMaxFolderLength+1) }},
		{"folder control char", func(d *MonitoringDashboard) { d.Folder = "bad\rfolder" }},
		{"too many tags", func(d *MonitoringDashboard) {
			d.Tags = make([]string, DashboardMaxTags+1)
			for i := range d.Tags {
				d.Tags[i] = "tag-" + string(rune('a'+i))
			}
		}},
		{"tag too long", func(d *MonitoringDashboard) { d.Tags = []string{strings.Repeat("t", DashboardMaxTagLength+1)} }},
		{"tag control char", func(d *MonitoringDashboard) { d.Tags = []string{"bad\ntag"} }},
		{"unknown required_permission", func(d *MonitoringDashboard) { d.RequiredPermission = "nonexistent:perm" }},
		{"negative schema_version", func(d *MonitoringDashboard) { d.SchemaVersion = -1 }},
		{"invalid refresh", func(d *MonitoringDashboard) { d.Spec.Refresh = "2s" }},
		{"invalid timezone", func(d *MonitoringDashboard) { d.Spec.Timezone = "America/New_York" }},
		{"time_range control char", func(d *MonitoringDashboard) { d.Spec.TimeRange.From = "now-\n1h" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := validCustomDashboard()
			tc.mutate(&d)
			if err := d.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}

	// Spec size cap (> 512 KiB).
	t.Run("spec exceeds 512KiB", func(t *testing.T) {
		d := validCustomDashboard()
		d.Spec.Panels[1].Targets[0].Expr = strings.Repeat("a", DashboardMaxSpecJSONBytes)
		if err := d.Validate(); err == nil {
			t.Fatalf("expected error when spec exceeds %d bytes", DashboardMaxSpecJSONBytes)
		}
	})
}

func TestMonitoringDashboard_ValidateVariablesAndPanels(t *testing.T) {
	t.Run("variable rules", func(t *testing.T) {
		cases := []struct {
			name string
			vars []DashboardVariable
		}{
			{"invalid name", []DashboardVariable{{Name: "1bad", Type: DashboardVariableTypeTextbox}}},
			{"duplicate name", []DashboardVariable{
				{Name: "env", Type: DashboardVariableTypeTextbox},
				{Name: "env", Type: DashboardVariableTypeCustom},
			}},
			{"invalid type", []DashboardVariable{{Name: "x", Type: "sql"}}},
			{"invalid datasource_kind", []DashboardVariable{{Name: "ds", Type: DashboardVariableTypeDatasource, DatasourceKind: "traces"}}},
			{"topology missing source", []DashboardVariable{{Name: "dev", Type: DashboardVariableTypeTopology}}},
			{"topology invalid source", []DashboardVariable{{Name: "dev", Type: DashboardVariableTypeTopology, TopologySource: "subnet"}}},
			{"non-topology with topology_source", []DashboardVariable{{Name: "q", Type: DashboardVariableTypeQuery, TopologySource: "device"}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				d := validCustomDashboard()
				d.Spec.Variables = tc.vars
				if err := d.Validate(); err == nil {
					t.Fatalf("expected variable validation error for %s", tc.name)
				}
			})
		}

		// Exceed max variables.
		d := validCustomDashboard()
		d.Spec.Variables = make([]DashboardVariable, DashboardMaxVariables+1)
		for i := range d.Spec.Variables {
			d.Spec.Variables[i] = DashboardVariable{
				Name: "v_" + strings.Repeat("a", 1) + string(rune('a'+(i%26))) + string(rune('0'+(i/26))),
				Type: DashboardVariableTypeTextbox,
			}
		}
		if err := d.Validate(); err == nil {
			t.Fatalf("expected error when exceeding max variables")
		}
	})

	t.Run("panel and target rules", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(*DashboardPanel)
		}{
			{"empty id", func(p *DashboardPanel) { p.ID = "" }},
			{"invalid type", func(p *DashboardPanel) { p.Type = "piechart" }},
			{"grid x negative", func(p *DashboardPanel) { p.GridPos.X = -1 }},
			{"grid y negative", func(p *DashboardPanel) { p.GridPos.Y = -1 }},
			{"grid w zero", func(p *DashboardPanel) { p.GridPos.W = 0 }},
			{"grid x+w > 24", func(p *DashboardPanel) { p.GridPos.X = 16; p.GridPos.W = 9 }},
			{"grid h zero", func(p *DashboardPanel) { p.GridPos.H = 0 }},
			{"grid h > 48", func(p *DashboardPanel) { p.GridPos.H = DashboardMaxPanelHeight + 1 }},
			{"non-row no targets", func(p *DashboardPanel) { p.Targets = nil }},
			{"duplicate ref_id", func(p *DashboardPanel) {
				p.Targets = append(p.Targets, PanelTarget{RefID: "A", Kind: PanelTargetKindMetrics, Expr: "up"})
			}},
			{"metrics empty expr", func(p *DashboardPanel) { p.Targets[0].Expr = "" }},
			{"logs missing expr and log_query", func(p *DashboardPanel) {
				p.Targets = []PanelTarget{{RefID: "A", Kind: PanelTargetKindLogs}}
			}},
			{"invalid target kind", func(p *DashboardPanel) { p.Targets[0].Kind = "traces" }},
			{"invalid target format", func(p *DashboardPanel) { p.Targets[0].Format = "csv" }},
			{"invalid target axis_side", func(p *DashboardPanel) { p.Targets[0].AxisSide = "top" }},
			{"invalid log_query mode", func(p *DashboardPanel) {
				p.Targets = []PanelTarget{{RefID: "A", Kind: PanelTargetKindLogs, LogQuery: &PanelLogQuery{Mode: "tail"}}}
			}},
			{"invalid log_query source_type", func(p *DashboardPanel) {
				p.Targets = []PanelTarget{{RefID: "A", Kind: PanelTargetKindLogs, LogQuery: &PanelLogQuery{Mode: "stream", SourceType: "audit"}}}
			}},
			{"invalid log_query group_by", func(p *DashboardPanel) {
				p.Targets = []PanelTarget{{RefID: "A", Kind: PanelTargetKindLogs, LogQuery: &PanelLogQuery{Mode: "histogram", GroupBy: "ip"}}}
			}},
			{"negative log_query limit", func(p *DashboardPanel) {
				p.Targets = []PanelTarget{{RefID: "A", Kind: PanelTargetKindLogs, LogQuery: &PanelLogQuery{Mode: "stream", Limit: -1}}}
			}},
			{"log_query topics control char", func(p *DashboardPanel) {
				p.Targets = []PanelTarget{{RefID: "A", Kind: PanelTargetKindLogs, LogQuery: &PanelLogQuery{Mode: "stream", Topics: []string{"sys\ntem"}}}}
			}},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				d := validCustomDashboard()
				tc.mutate(&d.Spec.Panels[1])
				if err := d.Validate(); err == nil {
					t.Fatalf("expected panel validation error for %s", tc.name)
				}
			})
		}

		// Row panel must not have targets.
		dRow := validCustomDashboard()
		dRow.Spec.Panels[0].Targets = []PanelTarget{{RefID: "A", Kind: PanelTargetKindMetrics, Expr: "up"}}
		if err := dRow.Validate(); err == nil {
			t.Fatalf("expected error for row panel with targets")
		}

		// Duplicate panel ID.
		dDup := validCustomDashboard()
		dDup.Spec.Panels[1].ID = dDup.Spec.Panels[0].ID
		if err := dDup.Validate(); err == nil {
			t.Fatalf("expected error for duplicate panel id")
		}

		// Valid structured logs panel.
		dLogs := validCustomDashboard()
		dLogs.Spec.Panels[1] = DashboardPanel{
			ID:      "logs-stream",
			Type:    DashboardPanelTypeLogs,
			Title:   "Device Logs",
			GridPos: PanelGridPos{X: 0, Y: 1, W: 24, H: 10},
			Targets: []PanelTarget{
				{
					RefID: "A",
					Kind:  PanelTargetKindLogs,
					LogQuery: &PanelLogQuery{
						Mode:       "stream",
						SourceType: "syslog",
						DeviceID:   "$device_id",
						Topics:     []string{"  $topics ", "", "  firewall  "},
						Limit:      200,
					},
				},
			},
			Options: PanelOptions{
				LogsOptions: &PanelLogsOptions{
					ShowTime:  boolPtr(true),
					SortOrder: "desc",
					PageSize:  intPtr(100),
				},
			},
		}
		if err := dLogs.Validate(); err != nil {
			t.Fatalf("valid logs panel rejected: %v", err)
		}
		gotTopics := dLogs.Spec.Panels[1].Targets[0].LogQuery.Topics
		if len(gotTopics) != 2 || gotTopics[0] != "$topics" || gotTopics[1] != "firewall" {
			t.Fatalf("normalized LogQuery.Topics = %v, want [$topics firewall]", gotTopics)
		}
	})
}

func TestMonitoringDashboard_ValidateOptionsOverridesAndDrilldown(t *testing.T) {
	// Valid rich panel options, overrides, and drilldown.
	d := validCustomDashboard()
	d.Spec.Panels[1].Options = PanelOptions{
		Unit:         "percent",
		Decimals:     intPtr(2),
		Min:          float64Ptr(0),
		Max:          float64Ptr(100),
		DrawStyle:    "line",
		BarAlignment: -1,
		Stacking:     "normal",
		FillOpacity:  intPtr(20),
		LineWidth:    intPtr(2),
		Legend:       &PanelLegendOptions{Show: true, Placement: "bottom", DisplayMode: "table", Calcs: []string{"mean", "max"}},
		Tooltip:      &PanelTooltipOptions{Mode: "multi", Sort: "desc"},
		TextMode:     "value_and_name",
		GraphMode:    "area",
		ReduceCalc:   "lastNotNull",
		Thresholds: &PanelThresholds{
			Mode:  "absolute",
			Style: "area",
			Steps: []PanelThresholdStep{
				{Value: nil, Color: "ok"},
				{Value: float64Ptr(80), Color: "warning"},
				{Value: float64Ptr(95), Color: "critical"},
			},
		},
		ValueMappings: []PanelValueMapping{
			{Type: "range", From: float64Ptr(0), To: float64Ptr(1), Text: "Normal", Color: "ok"},
		},
		Transformations: []PanelTransformation{
			{ID: "seriesToRows", Options: map[string]any{}},
			{ID: "sortBy", Options: map[string]any{"field": "Value", "desc": true}},
		},
		BarOrientation: "horizontal",
		BarDisplayMode: "gradient",
		RowHeight:      float64Ptr(0.8),
		HeatmapScale: &PanelHeatmapScale{
			Scale:    "exponential",
			Exponent: float64Ptr(0.5),
			Steps:    intPtr(64),
			CellGap:  intPtr(1),
			FilterLE: float64Ptr(1e-9),
		},
		LeftYAxis:  &PanelAxisOptions{Label: "CPU %", Unit: "percent", Min: float64Ptr(0), Max: float64Ptr(100), Decimals: intPtr(1)},
		RightYAxis: &PanelAxisOptions{Label: "Count", Unit: "short", Decimals: intPtr(0)},
	}
	d.Spec.Panels[1].Overrides = []PanelFieldOverride{
		{
			Matcher:  PanelOverrideMatcher{ID: "byFrameRefID", Value: "A"},
			AxisSide: "right",
			Unit:     "percent",
			Decimals: intPtr(1),
		},
	}
	d.Spec.Panels[1].Drilldown = &PanelDrilldown{
		TargetDashboardUID: BuiltinDashboardUIDDeviceOperations,
		TargetTab:          "dashboards",
		Params:             map[string]string{"device_id": "${label.device_id}"},
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("rich valid dashboard rejected: %v", err)
	}

	invalidCases := []struct {
		name   string
		mutate func(*DashboardPanel)
	}{
		{"decimals > 6", func(p *DashboardPanel) { p.Options.Decimals = intPtr(7) }},
		{"min > max", func(p *DashboardPanel) { p.Options.Min = float64Ptr(10); p.Options.Max = float64Ptr(5) }},
		{"min NaN", func(p *DashboardPanel) { p.Options.Min = float64Ptr(math.NaN()) }},
		{"bad draw_style", func(p *DashboardPanel) { p.Options.DrawStyle = "area" }},
		{"bad bar_alignment", func(p *DashboardPanel) { p.Options.BarAlignment = 2 }},
		{"bad stacking", func(p *DashboardPanel) { p.Options.Stacking = "full" }},
		{"fill_opacity > 100", func(p *DashboardPanel) { p.Options.FillOpacity = intPtr(101) }},
		{"line_width > 10", func(p *DashboardPanel) { p.Options.LineWidth = intPtr(11) }},
		{"bad legend placement", func(p *DashboardPanel) { p.Options.Legend = &PanelLegendOptions{Placement: "top"} }},
		{"bad tooltip mode", func(p *DashboardPanel) { p.Options.Tooltip = &PanelTooltipOptions{Mode: "all"} }},
		{"bad text_mode", func(p *DashboardPanel) { p.Options.TextMode = "label" }},
		{"bad graph_mode", func(p *DashboardPanel) { p.Options.GraphMode = "bars" }},
		{"bad reduce_calc", func(p *DashboardPanel) { p.Options.ReduceCalc = "median" }},
		{"threshold missing color", func(p *DashboardPanel) {
			p.Options.Thresholds = &PanelThresholds{Steps: []PanelThresholdStep{{Value: nil, Color: ""}}}
		}},
		{"threshold NaN value", func(p *DashboardPanel) {
			p.Options.Thresholds = &PanelThresholds{Steps: []PanelThresholdStep{{Value: float64Ptr(math.NaN()), Color: "ok"}}}
		}},
		{"bad value_mapping type", func(p *DashboardPanel) {
			p.Options.ValueMappings = []PanelValueMapping{{Type: "glob", Text: "x"}}
		}},
		{"value_mapping from > to", func(p *DashboardPanel) {
			p.Options.ValueMappings = []PanelValueMapping{{Type: "range", From: float64Ptr(5), To: float64Ptr(1), Text: "x"}}
		}},
		{"bad transformation id", func(p *DashboardPanel) {
			p.Options.Transformations = []PanelTransformation{{ID: "joinByField"}}
		}},
		{"bad row_height", func(p *DashboardPanel) { p.Options.RowHeight = float64Ptr(1.5) }},
		{"bad heatmap scale", func(p *DashboardPanel) { p.Options.HeatmapScale = &PanelHeatmapScale{Scale: "sqrt"} }},
		{"bad logs sort_order", func(p *DashboardPanel) { p.Options.LogsOptions = &PanelLogsOptions{SortOrder: "newest"} }},
		{"bad right_y_axis decimals", func(p *DashboardPanel) { p.Options.RightYAxis = &PanelAxisOptions{Decimals: intPtr(-1)} }},
		{"bad override matcher", func(p *DashboardPanel) {
			p.Overrides = []PanelFieldOverride{{Matcher: PanelOverrideMatcher{ID: "byType", Value: "number"}}}
		}},
		{"override empty matcher value", func(p *DashboardPanel) {
			p.Overrides = []PanelFieldOverride{{Matcher: PanelOverrideMatcher{ID: "byName", Value: "  "}}}
		}},
		{"bad drilldown tab", func(p *DashboardPanel) {
			p.Drilldown = &PanelDrilldown{TargetTab: "alerts"}
		}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			dash := validCustomDashboard()
			tc.mutate(&dash.Spec.Panels[1])
			if err := dash.Validate(); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
