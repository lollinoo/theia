package domain

// This file defines the declarative MonitoringDashboard domain contract,
// normalization/validation rules, and repository interface for Milestone 4+.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Schema version, canonical built-in preset UIDs, and validation bounds.
const (
	DashboardCurrentSchemaVersion = 1

	BuiltinDashboardUIDDeviceOperations = "builtin-device-operations"
	BuiltinDashboardUIDDeviceLogs       = "builtin-device-logs"
	BuiltinDashboardUIDTheiaMetrics     = "builtin-theia-metrics"
	BuiltinDashboardUIDFleetOverview    = "builtin-fleet-overview"

	DashboardDefaultFolder        = "General"
	DashboardDefaultTimeFrom      = "now-1h"
	DashboardDefaultTimeTo        = "now"
	DashboardDefaultTimezone      = "browser"
	DashboardMaxUIDLength         = 64
	DashboardMaxTitleLength       = 160
	DashboardMaxDescriptionLength = 1024
	DashboardMaxFolderLength      = 80
	DashboardMaxTags              = 20
	DashboardMaxTagLength         = 40
	DashboardMaxPanels            = 100 // theia-metrics = 65 data + 12 row = 77
	DashboardMaxVariables         = 30
	DashboardMaxTargetsPerPanel   = 12
	DashboardMaxThresholds        = 16
	DashboardMaxValueMappings     = 32
	DashboardMaxTransformations   = 16
	DashboardMaxOverrides         = 24
	DashboardMaxSpecJSONBytes     = 512 * 1024 // 512 KiB (safely under 1 MiB API body cap)
	DashboardGridColumns          = 24
	DashboardMaxPanelHeight       = 48
)

// Sentinel errors returned by MonitoringDashboardRepository implementations.
var (
	ErrMonitoringDashboardNotFound         = errors.New("monitoring dashboard not found")
	ErrMonitoringDashboardConflict         = errors.New("monitoring dashboard with this uid already exists")
	ErrMonitoringDashboardBuiltinProtected = errors.New("built-in monitoring dashboard is read-only")
)

// DashboardVariableType identifies how a template variable resolves its selectable values.
type DashboardVariableType string

const (
	DashboardVariableTypeQuery      DashboardVariableType = "query"
	DashboardVariableTypeTopology   DashboardVariableType = "topology"
	DashboardVariableTypeDatasource DashboardVariableType = "datasource"
	DashboardVariableTypeCustom     DashboardVariableType = "custom"
	DashboardVariableTypeTextbox    DashboardVariableType = "textbox"
)

// DashboardPanelType identifies the visualization renderer or row divider for a panel.
type DashboardPanelType string

const (
	DashboardPanelTypeTimeSeries    DashboardPanelType = "timeseries"
	DashboardPanelTypeStat          DashboardPanelType = "stat"
	DashboardPanelTypeGauge         DashboardPanelType = "gauge"
	DashboardPanelTypeStateTimeline DashboardPanelType = "state-timeline"
	DashboardPanelTypeTable         DashboardPanelType = "table"
	DashboardPanelTypeHeatmap       DashboardPanelType = "heatmap"
	DashboardPanelTypeBarChart      DashboardPanelType = "barchart"
	DashboardPanelTypeBarGauge      DashboardPanelType = "bargauge"
	DashboardPanelTypeLogs          DashboardPanelType = "logs"
	DashboardPanelTypeRow           DashboardPanelType = "row"
)

// PanelTargetKind distinguishes metrics (PromQL) and logs (VictoriaLogs/LogsQL) panel targets.
type PanelTargetKind string

const (
	PanelTargetKindMetrics PanelTargetKind = "metrics"
	PanelTargetKindLogs    PanelTargetKind = "logs"
)

var (
	dashboardUIDPattern          = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	dashboardVariableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

// MonitoringDashboard is the full persisted declarative monitoring dashboard.
type MonitoringDashboard struct {
	ID                 string        `json:"id"`
	UID                string        `json:"uid"`
	Title              string        `json:"title"`
	Description        string        `json:"description"`
	Folder             string        `json:"folder"`
	Tags               []string      `json:"tags"`
	IsBuiltin          bool          `json:"is_builtin"`
	BuiltinVersion     int           `json:"builtin_version"`
	RequiredPermission string        `json:"required_permission,omitempty"`
	SchemaVersion      int           `json:"schema_version"`
	Spec               DashboardSpec `json:"spec"`
	CreatedBy          *string       `json:"created_by,omitempty"`
	CreatedByUsername  string        `json:"created_by_username,omitempty"`
	UpdatedBy          *string       `json:"updated_by,omitempty"`
	UpdatedByUsername  string        `json:"updated_by_username,omitempty"`
	CreatedAt          time.Time     `json:"created_at"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

// DashboardSummary is the lightweight list/gallery projection omitting Spec.
type DashboardSummary struct {
	ID                 string    `json:"id"`
	UID                string    `json:"uid"`
	Title              string    `json:"title"`
	Description        string    `json:"description"`
	Folder             string    `json:"folder"`
	Tags               []string  `json:"tags"`
	IsBuiltin          bool      `json:"is_builtin"`
	BuiltinVersion     int       `json:"builtin_version"`
	RequiredPermission string    `json:"required_permission,omitempty"`
	SchemaVersion      int       `json:"schema_version"`
	PanelCount         int       `json:"panel_count"`
	CreatedBy          *string   `json:"created_by,omitempty"`
	CreatedByUsername  string    `json:"created_by_username,omitempty"`
	UpdatedBy          *string   `json:"updated_by,omitempty"`
	UpdatedByUsername  string    `json:"updated_by_username,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// DashboardSpec holds the declarative layout, time defaults, template variables, and flat 24-col panels.
type DashboardSpec struct {
	TimeRange DashboardTimeRange  `json:"time_range"`
	Refresh   string              `json:"refresh,omitempty"`
	Timezone  string              `json:"timezone,omitempty"`
	Variables []DashboardVariable `json:"variables"`
	Panels    []DashboardPanel    `json:"panels"`
}

// DashboardTimeRange defines the default relative or absolute query window.
type DashboardTimeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DashboardVariable defines an interactive dashboard template variable.
type DashboardVariable struct {
	Name                string                `json:"name"`
	Label               string                `json:"label,omitempty"`
	Type                DashboardVariableType `json:"type"`
	DatasourceKind      DatasourceKind        `json:"datasource_kind,omitempty"`
	DatasourceUID       string                `json:"datasource_uid,omitempty"`
	Query               string                `json:"query,omitempty"`
	TopologySource      string                `json:"topology_source,omitempty"`
	Options             []VariableOption      `json:"options,omitempty"`
	Multi               bool                  `json:"multi,omitempty"`
	IncludeAll          bool                  `json:"include_all,omitempty"`
	AllValue            string                `json:"all_value,omitempty"`
	DefaultValue        string                `json:"default_value,omitempty"`
	Hide                bool                  `json:"hide,omitempty"`
	RefreshOnTimeChange bool                  `json:"refresh_on_time_change,omitempty"`
}

// VariableOption defines a label/value choice for custom dashboard variables.
type VariableOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// DashboardPanel represents one visualization panel or collapsible row divider on the 24-column grid.
type DashboardPanel struct {
	ID            string               `json:"id"`
	Type          DashboardPanelType   `json:"type"`
	Title         string               `json:"title"`
	Description   string               `json:"description,omitempty"`
	Collapsed     bool                 `json:"collapsed,omitempty"`
	GridPos       PanelGridPos         `json:"grid_pos"`
	DatasourceUID string               `json:"datasource_uid,omitempty"`
	Targets       []PanelTarget        `json:"targets,omitempty"`
	Options       PanelOptions         `json:"options,omitempty"`
	Overrides     []PanelFieldOverride `json:"overrides,omitempty"`
	Drilldown     *PanelDrilldown      `json:"drilldown,omitempty"`
}

// PanelGridPos encodes 24-column react-grid-layout compatible coordinates.
type PanelGridPos struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// PanelTarget defines a single metrics or logs query backing a dashboard panel.
type PanelTarget struct {
	RefID        string          `json:"ref_id"`
	Kind         PanelTargetKind `json:"kind"`
	Expr         string          `json:"expr,omitempty"`
	Instant      bool            `json:"instant,omitempty"`
	Format       string          `json:"format,omitempty"`
	LegendFormat string          `json:"legend_format,omitempty"`
	AxisSide     string          `json:"axis_side,omitempty"`
	Unit         string          `json:"unit,omitempty"`
	Hide         bool            `json:"hide,omitempty"`
	LogQuery     *PanelLogQuery  `json:"log_query,omitempty"`
}

// PanelLogQuery defines structured filter parameters for VictoriaLogs panels.
type PanelLogQuery struct {
	Mode         string   `json:"mode"`
	SourceType   string   `json:"source_type,omitempty"`
	DeviceID     string   `json:"device_id,omitempty"`
	AreaID       string   `json:"area_id,omitempty"`
	Vendor       string   `json:"vendor,omitempty"`
	Severities   []string `json:"severities,omitempty"`
	Topics       []string `json:"topics,omitempty"`
	Search       string   `json:"search,omitempty"`
	IncludeRegex string   `json:"include_regex,omitempty"`
	ExcludeRegex string   `json:"exclude_regex,omitempty"`
	GroupBy      string   `json:"group_by,omitempty"`
	Step         string   `json:"step,omitempty"`
	Limit        int      `json:"limit,omitempty"`
}

// PanelOptions holds flat visualization configuration shared across panel types.
type PanelOptions struct {
	Unit            string                `json:"unit,omitempty"`
	Decimals        *int                  `json:"decimals,omitempty"`
	Min             *float64              `json:"min,omitempty"`
	Max             *float64              `json:"max,omitempty"`
	DrawStyle       string                `json:"draw_style,omitempty"`
	BarAlignment    int                   `json:"bar_alignment,omitempty"`
	Stacking        string                `json:"stacking,omitempty"`
	FillOpacity     *int                  `json:"fill_opacity,omitempty"`
	LineWidth       *int                  `json:"line_width,omitempty"`
	SpanNulls       bool                  `json:"span_nulls,omitempty"`
	Legend          *PanelLegendOptions   `json:"legend,omitempty"`
	Tooltip         *PanelTooltipOptions  `json:"tooltip,omitempty"`
	TextMode        string                `json:"text_mode,omitempty"`
	LabelField      string                `json:"label_field,omitempty"`
	GraphMode       string                `json:"graph_mode,omitempty"`
	ReduceCalc      string                `json:"reduce_calc,omitempty"`
	Thresholds      *PanelThresholds      `json:"thresholds,omitempty"`
	ValueMappings   []PanelValueMapping   `json:"value_mappings,omitempty"`
	Transformations []PanelTransformation `json:"transformations,omitempty"`
	BarOrientation  string                `json:"bar_orientation,omitempty"`
	BarDisplayMode  string                `json:"bar_display_mode,omitempty"`
	ShowUnfilled    *bool                 `json:"show_unfilled,omitempty"`
	MergeValues     *bool                 `json:"merge_values,omitempty"`
	RowHeight       *float64              `json:"row_height,omitempty"`
	HeatmapScale    *PanelHeatmapScale    `json:"heatmap_scale,omitempty"`
	LogsOptions     *PanelLogsOptions     `json:"logs_options,omitempty"`
	LeftYAxis       *PanelAxisOptions     `json:"left_y_axis,omitempty"`
	RightYAxis      *PanelAxisOptions     `json:"right_y_axis,omitempty"`
}

// PanelLegendOptions configures chart legend visibility, placement, and summary calculations.
type PanelLegendOptions struct {
	Show        bool     `json:"show"`
	Placement   string   `json:"placement,omitempty"`
	DisplayMode string   `json:"display_mode,omitempty"`
	Calcs       []string `json:"calcs,omitempty"`
}

// PanelTooltipOptions configures hover tooltip aggregation and sort order.
type PanelTooltipOptions struct {
	Mode string `json:"mode,omitempty"`
	Sort string `json:"sort,omitempty"`
}

// PanelThresholds defines color steps for stats, gauges, bar gauges, and time-series overlays.
type PanelThresholds struct {
	Mode  string               `json:"mode,omitempty"`
	Style string               `json:"style,omitempty"`
	Steps []PanelThresholdStep `json:"steps"`
}

// PanelThresholdStep pairs a threshold lower bound (nil for base step) with a semantic color.
type PanelThresholdStep struct {
	Value *float64 `json:"value"`
	Color string   `json:"color"`
}

// PanelValueMapping maps raw numeric or string values to display text and optional color.
type PanelValueMapping struct {
	Type  string   `json:"type"`
	Match string   `json:"match,omitempty"`
	From  *float64 `json:"from,omitempty"`
	To    *float64 `json:"to,omitempty"`
	Text  string   `json:"text"`
	Color string   `json:"color,omitempty"`
}

// PanelTransformation defines a declarative post-query frame transformation.
type PanelTransformation struct {
	ID      string         `json:"id"`
	Options map[string]any `json:"options,omitempty"`
}

// PanelHeatmapScale configures bucket scaling and rendering for heatmap panels.
type PanelHeatmapScale struct {
	Scale       string   `json:"scale,omitempty"`
	Exponent    *float64 `json:"exponent,omitempty"`
	Steps       *int     `json:"steps,omitempty"`
	CellGap     *int     `json:"cell_gap,omitempty"`
	FilterLE    *float64 `json:"filter_le,omitempty"`
	ColorScheme string   `json:"color_scheme,omitempty"`
}

// PanelLogsOptions configures log stream panel display behavior.
type PanelLogsOptions struct {
	ShowTime       *bool  `json:"show_time,omitempty"`
	ShowLabels     *bool  `json:"show_labels,omitempty"`
	WrapLogMessage *bool  `json:"wrap_log_message,omitempty"`
	SortOrder      string `json:"sort_order,omitempty"`
	EnableDetails  *bool  `json:"enable_details,omitempty"`
	PageSize       *int   `json:"page_size,omitempty"`
}

// PanelAxisOptions configures left or right Y-axis labels, units, bounds, and precision.
type PanelAxisOptions struct {
	Label    string   `json:"label,omitempty"`
	Unit     string   `json:"unit,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Decimals *int     `json:"decimals,omitempty"`
}

// PanelFieldOverride applies targeted visual overrides to matching series or columns.
type PanelFieldOverride struct {
	Matcher    PanelOverrideMatcher `json:"matcher"`
	AxisSide   string               `json:"axis_side,omitempty"`
	Unit       string               `json:"unit,omitempty"`
	Color      string               `json:"color,omitempty"`
	Title      string               `json:"title,omitempty"`
	Decimals   *int                 `json:"decimals,omitempty"`
	Thresholds *PanelThresholds     `json:"thresholds,omitempty"`
}

// PanelOverrideMatcher selects which series or fields a PanelFieldOverride applies to.
type PanelOverrideMatcher struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// PanelDrilldown defines cross-dashboard or cross-tab navigation from a panel or row click.
type PanelDrilldown struct {
	TargetDashboardUID string            `json:"target_dashboard_uid,omitempty"`
	TargetTab          string            `json:"target_tab,omitempty"`
	Params             map[string]string `json:"params,omitempty"`
}

// DashboardListFilter filters visible dashboards in MonitoringDashboardRepository.List.
type DashboardListFilter struct {
	Folder       string
	Tag          string
	Search       string
	IsBuiltin    *bool
	AllowedPerms map[string]bool // nil = no extra permission filtering; handler passes caller's permission set
}

// MonitoringDashboardRepository defines persistence operations for built-in and custom dashboards.
type MonitoringDashboardRepository interface {
	List(ctx context.Context, filter DashboardListFilter) ([]DashboardSummary, []string, error)
	GetByID(ctx context.Context, id string) (*MonitoringDashboard, error)
	GetByUID(ctx context.Context, uid string) (*MonitoringDashboard, error)
	Create(ctx context.Context, dashboard *MonitoringDashboard) (*MonitoringDashboard, error)
	Update(ctx context.Context, id string, dashboard *MonitoringDashboard) (*MonitoringDashboard, error)
	Delete(ctx context.Context, id string) error
	SyncBuiltinDashboards(ctx context.Context, builtins []MonitoringDashboard) error
}

// PanelCount returns the number of data panels, excluding collapsible row dividers.
func (d MonitoringDashboard) PanelCount() int {
	count := 0
	for _, p := range d.Spec.Panels {
		if p.Type != DashboardPanelTypeRow {
			count++
		}
	}
	return count
}

// Summary returns a lightweight DashboardSummary projection of the dashboard.
func (d MonitoringDashboard) Summary() DashboardSummary {
	tags := make([]string, len(d.Tags))
	copy(tags, d.Tags)

	var createdBy *string
	if d.CreatedBy != nil {
		v := *d.CreatedBy
		createdBy = &v
	}
	var updatedBy *string
	if d.UpdatedBy != nil {
		v := *d.UpdatedBy
		updatedBy = &v
	}

	return DashboardSummary{
		ID:                 d.ID,
		UID:                d.UID,
		Title:              d.Title,
		Description:        d.Description,
		Folder:             d.Folder,
		Tags:               tags,
		IsBuiltin:          d.IsBuiltin,
		BuiltinVersion:     d.BuiltinVersion,
		RequiredPermission: d.RequiredPermission,
		SchemaVersion:      d.SchemaVersion,
		PanelCount:         d.PanelCount(),
		CreatedBy:          createdBy,
		CreatedByUsername:  d.CreatedByUsername,
		UpdatedBy:          updatedBy,
		UpdatedByUsername:  d.UpdatedByUsername,
		CreatedAt:          d.CreatedAt,
		UpdatedAt:          d.UpdatedAt,
	}
}

// Normalize canonicalizes whitespace, casing, defaults, and non-nil slices on a MonitoringDashboard.
func (d *MonitoringDashboard) Normalize() {
	if d == nil {
		return
	}

	d.ID = strings.TrimSpace(d.ID)
	d.UID = strings.ToLower(strings.TrimSpace(d.UID))
	d.Title = strings.TrimSpace(d.Title)
	d.Description = strings.TrimSpace(d.Description)
	d.Folder = strings.TrimSpace(d.Folder)
	if d.Folder == "" {
		d.Folder = DashboardDefaultFolder
	}
	d.RequiredPermission = strings.TrimSpace(d.RequiredPermission)

	if d.SchemaVersion == 0 {
		d.SchemaVersion = DashboardCurrentSchemaVersion
	}

	seenTags := make(map[string]struct{}, len(d.Tags))
	normalizedTags := make([]string, 0, len(d.Tags))
	for _, rawTag := range d.Tags {
		tag := strings.ToLower(strings.TrimSpace(rawTag))
		if tag == "" {
			continue
		}
		if _, exists := seenTags[tag]; exists {
			continue
		}
		seenTags[tag] = struct{}{}
		normalizedTags = append(normalizedTags, tag)
	}
	d.Tags = normalizedTags

	d.Spec.TimeRange.From = strings.TrimSpace(d.Spec.TimeRange.From)
	if d.Spec.TimeRange.From == "" {
		d.Spec.TimeRange.From = DashboardDefaultTimeFrom
	}
	d.Spec.TimeRange.To = strings.TrimSpace(d.Spec.TimeRange.To)
	if d.Spec.TimeRange.To == "" {
		d.Spec.TimeRange.To = DashboardDefaultTimeTo
	}
	d.Spec.Refresh = strings.TrimSpace(d.Spec.Refresh)
	d.Spec.Timezone = strings.ToLower(strings.TrimSpace(d.Spec.Timezone))
	if d.Spec.Timezone == "" {
		d.Spec.Timezone = DashboardDefaultTimezone
	}

	if d.Spec.Variables == nil {
		d.Spec.Variables = []DashboardVariable{}
	}
	for i := range d.Spec.Variables {
		v := &d.Spec.Variables[i]
		v.Name = strings.TrimSpace(v.Name)
		v.Label = strings.TrimSpace(v.Label)
		v.Type = DashboardVariableType(strings.ToLower(strings.TrimSpace(string(v.Type))))
		v.DatasourceKind = DatasourceKind(strings.ToLower(strings.TrimSpace(string(v.DatasourceKind))))
		v.DatasourceUID = strings.TrimSpace(v.DatasourceUID)
		v.Query = strings.TrimSpace(v.Query)
		v.TopologySource = strings.ToLower(strings.TrimSpace(v.TopologySource))
	}

	if d.Spec.Panels == nil {
		d.Spec.Panels = []DashboardPanel{}
	}
	for i := range d.Spec.Panels {
		p := &d.Spec.Panels[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Type = DashboardPanelType(strings.ToLower(strings.TrimSpace(string(p.Type))))
		p.Title = strings.TrimSpace(p.Title)
		p.Description = strings.TrimSpace(p.Description)
		p.DatasourceUID = strings.TrimSpace(p.DatasourceUID)
		for j := range p.Targets {
			t := &p.Targets[j]
			t.RefID = strings.TrimSpace(t.RefID)
			t.Kind = PanelTargetKind(strings.ToLower(strings.TrimSpace(string(t.Kind))))
			t.Expr = strings.TrimSpace(t.Expr)
			t.Format = strings.ToLower(strings.TrimSpace(t.Format))
			t.AxisSide = strings.ToLower(strings.TrimSpace(t.AxisSide))
			if t.LogQuery != nil {
				t.LogQuery.Mode = strings.ToLower(strings.TrimSpace(t.LogQuery.Mode))
				t.LogQuery.SourceType = strings.ToLower(strings.TrimSpace(t.LogQuery.SourceType))
				t.LogQuery.GroupBy = strings.ToLower(strings.TrimSpace(t.LogQuery.GroupBy))
				if len(t.LogQuery.Topics) > 0 {
					normalizedTopics := make([]string, 0, len(t.LogQuery.Topics))
					for _, rawTopic := range t.LogQuery.Topics {
						if topic := strings.TrimSpace(rawTopic); topic != "" {
							normalizedTopics = append(normalizedTopics, topic)
						}
					}
					if len(normalizedTopics) > 0 {
						t.LogQuery.Topics = normalizedTopics
					} else {
						t.LogQuery.Topics = nil
					}
				}
			}
		}
	}
}

// IsReservedCustomDashboardUID reports whether uid is reserved by built-in dashboards
// or static API sub-routes and therefore disallowed for custom dashboards.
func IsReservedCustomDashboardUID(uid string) bool {
	u := strings.ToLower(strings.TrimSpace(uid))
	return strings.HasPrefix(u, "builtin-") || u == "presets" || u == "import"
}

// Validate normalizes and validates a MonitoringDashboard against schema, RBAC, and size invariants.
func (d *MonitoringDashboard) Validate() error {
	if d == nil {
		return errors.New("monitoring dashboard is required")
	}

	d.Normalize()

	if d.IsBuiltin {
		if d.UID == "" {
			return errors.New("built-in dashboard uid is required")
		}
		if len(d.UID) > DashboardMaxUIDLength || !dashboardUIDPattern.MatchString(d.UID) {
			return fmt.Errorf("invalid dashboard uid %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", d.UID)
		}
		if !strings.HasPrefix(d.UID, "builtin-") {
			return fmt.Errorf("built-in dashboard uid %q must start with builtin-", d.UID)
		}
		if d.BuiltinVersion < 1 {
			return errors.New("built-in dashboard builtin_version must be >= 1")
		}
	} else {
		if d.UID != "" {
			if len(d.UID) > DashboardMaxUIDLength || !dashboardUIDPattern.MatchString(d.UID) {
				return fmt.Errorf("invalid dashboard uid %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", d.UID)
			}
			if strings.HasPrefix(d.UID, "builtin-") {
				return fmt.Errorf("dashboard uid %q uses reserved builtin- prefix", d.UID)
			}
			if IsReservedCustomDashboardUID(d.UID) {
				return fmt.Errorf("dashboard uid %q is reserved", d.UID)
			}
		}
		if d.BuiltinVersion != 0 {
			return errors.New("non-built-in dashboard builtin_version must be 0")
		}
	}

	if d.Title == "" {
		return errors.New("dashboard title is required")
	}
	if utf8.RuneCountInString(d.Title) > DashboardMaxTitleLength {
		return fmt.Errorf("dashboard title exceeds maximum length of %d characters", DashboardMaxTitleLength)
	}
	if containsDisallowedControlChars(d.Title) {
		return errors.New("dashboard title contains disallowed control characters")
	}

	if utf8.RuneCountInString(d.Description) > DashboardMaxDescriptionLength {
		return fmt.Errorf("dashboard description exceeds maximum length of %d characters", DashboardMaxDescriptionLength)
	}
	if strings.ContainsRune(d.Description, '\x00') {
		return errors.New("dashboard description contains NUL byte")
	}

	if d.Folder == "" {
		return errors.New("dashboard folder is required")
	}
	if utf8.RuneCountInString(d.Folder) > DashboardMaxFolderLength {
		return fmt.Errorf("dashboard folder exceeds maximum length of %d characters", DashboardMaxFolderLength)
	}
	if containsDisallowedControlChars(d.Folder) {
		return errors.New("dashboard folder contains disallowed control characters")
	}

	if len(d.Tags) > DashboardMaxTags {
		return fmt.Errorf("dashboard tags exceeds maximum of %d tags", DashboardMaxTags)
	}
	for _, tag := range d.Tags {
		if utf8.RuneCountInString(tag) > DashboardMaxTagLength {
			return fmt.Errorf("dashboard tag %q exceeds maximum length of %d characters", tag, DashboardMaxTagLength)
		}
		if containsDisallowedControlChars(tag) {
			return fmt.Errorf("dashboard tag %q contains disallowed control characters", tag)
		}
	}

	if d.RequiredPermission != "" && !isValidSystemPermission(d.RequiredPermission) {
		return fmt.Errorf("unsupported required_permission %q", d.RequiredPermission)
	}

	if d.SchemaVersion < 1 {
		return errors.New("dashboard schema_version must be >= 1")
	}

	specBytes, err := json.Marshal(d.Spec)
	if err != nil {
		return fmt.Errorf("marshal dashboard spec: %w", err)
	}
	if len(specBytes) > DashboardMaxSpecJSONBytes {
		return fmt.Errorf("dashboard spec exceeds maximum size of %d bytes", DashboardMaxSpecJSONBytes)
	}

	if err := validateDashboardSpec(&d.Spec); err != nil {
		return err
	}

	return nil
}

func validateDashboardSpec(spec *DashboardSpec) error {
	if containsDisallowedControlChars(spec.TimeRange.From) || containsDisallowedControlChars(spec.TimeRange.To) {
		return errors.New("spec.time_range contains disallowed control characters")
	}

	switch spec.Refresh {
	case "", "5s", "10s", "15s", "30s", "1m", "5m", "15m", "30m", "1h":
	default:
		return fmt.Errorf("unsupported spec.refresh %q", spec.Refresh)
	}

	switch spec.Timezone {
	case "browser", "utc":
	default:
		return fmt.Errorf("unsupported spec.timezone %q", spec.Timezone)
	}

	if len(spec.Variables) > DashboardMaxVariables {
		return fmt.Errorf("spec.variables exceeds maximum of %d variables", DashboardMaxVariables)
	}
	seenVars := make(map[string]struct{}, len(spec.Variables))
	for i := range spec.Variables {
		if err := validateDashboardVariable(&spec.Variables[i], seenVars); err != nil {
			return fmt.Errorf("spec.variables[%d]: %w", i, err)
		}
	}

	if len(spec.Panels) > DashboardMaxPanels {
		return fmt.Errorf("spec.panels exceeds maximum of %d panels", DashboardMaxPanels)
	}
	seenPanels := make(map[string]struct{}, len(spec.Panels))
	for i := range spec.Panels {
		if err := validateDashboardPanel(&spec.Panels[i], seenPanels); err != nil {
			return fmt.Errorf("spec.panels[%d]: %w", i, err)
		}
	}

	return nil
}

func validateDashboardVariable(v *DashboardVariable, seen map[string]struct{}) error {
	if v.Name == "" || !dashboardVariableNamePattern.MatchString(v.Name) {
		return fmt.Errorf("invalid variable name %q: must match ^[A-Za-z_][A-Za-z0-9_]{0,63}$", v.Name)
	}
	if _, dup := seen[v.Name]; dup {
		return fmt.Errorf("duplicate variable name %q", v.Name)
	}
	seen[v.Name] = struct{}{}

	if containsDisallowedControlChars(v.Label) {
		return errors.New("variable label contains disallowed control characters")
	}

	switch v.Type {
	case DashboardVariableTypeQuery,
		DashboardVariableTypeTopology,
		DashboardVariableTypeDatasource,
		DashboardVariableTypeCustom,
		DashboardVariableTypeTextbox:
	default:
		return fmt.Errorf("unsupported variable type %q", v.Type)
	}

	if v.DatasourceKind != "" && v.DatasourceKind != DatasourceKindMetrics && v.DatasourceKind != DatasourceKindLogs {
		return fmt.Errorf("unsupported variable datasource_kind %q", v.DatasourceKind)
	}

	if v.Type == DashboardVariableTypeTopology {
		switch v.TopologySource {
		case "device", "area", "vendor", "map":
		default:
			return fmt.Errorf("invalid topology_source %q for topology variable", v.TopologySource)
		}
	} else if v.TopologySource != "" {
		return fmt.Errorf("topology_source is only valid for topology variables")
	}

	return nil
}

func validateDashboardPanel(p *DashboardPanel, seen map[string]struct{}) error {
	if p.ID == "" {
		return errors.New("panel id is required")
	}
	if containsDisallowedControlChars(p.ID) {
		return errors.New("panel id contains disallowed control characters")
	}
	if _, dup := seen[p.ID]; dup {
		return fmt.Errorf("duplicate panel id %q", p.ID)
	}
	seen[p.ID] = struct{}{}

	if containsDisallowedControlChars(p.Title) {
		return errors.New("panel title contains disallowed control characters")
	}
	if strings.ContainsRune(p.Description, '\x00') {
		return errors.New("panel description contains NUL byte")
	}

	switch p.Type {
	case DashboardPanelTypeTimeSeries,
		DashboardPanelTypeStat,
		DashboardPanelTypeGauge,
		DashboardPanelTypeStateTimeline,
		DashboardPanelTypeTable,
		DashboardPanelTypeHeatmap,
		DashboardPanelTypeBarChart,
		DashboardPanelTypeBarGauge,
		DashboardPanelTypeLogs,
		DashboardPanelTypeRow:
	default:
		return fmt.Errorf("unsupported panel type %q", p.Type)
	}

	if err := validatePanelGridPos(p.GridPos); err != nil {
		return err
	}

	if p.Type == DashboardPanelTypeRow {
		if len(p.Targets) > 0 {
			return errors.New("row panel must not have targets")
		}
	} else {
		if len(p.Targets) == 0 {
			return errors.New("panel must have at least one target")
		}
		if len(p.Targets) > DashboardMaxTargetsPerPanel {
			return fmt.Errorf("panel targets exceeds maximum of %d", DashboardMaxTargetsPerPanel)
		}
		seenRefs := make(map[string]struct{}, len(p.Targets))
		for i := range p.Targets {
			if err := validatePanelTarget(&p.Targets[i], seenRefs); err != nil {
				return fmt.Errorf("targets[%d]: %w", i, err)
			}
		}
	}

	if err := validatePanelOptions(&p.Options); err != nil {
		return fmt.Errorf("options: %w", err)
	}

	if len(p.Overrides) > DashboardMaxOverrides {
		return fmt.Errorf("panel overrides exceeds maximum of %d", DashboardMaxOverrides)
	}
	for i := range p.Overrides {
		if err := validatePanelFieldOverride(&p.Overrides[i]); err != nil {
			return fmt.Errorf("overrides[%d]: %w", i, err)
		}
	}

	if p.Drilldown != nil {
		if err := validatePanelDrilldown(p.Drilldown); err != nil {
			return fmt.Errorf("drilldown: %w", err)
		}
	}

	return nil
}

func validatePanelGridPos(pos PanelGridPos) error {
	if pos.X < 0 || pos.X >= DashboardGridColumns {
		return fmt.Errorf("grid_pos.x (%d) must be in 0..%d", pos.X, DashboardGridColumns-1)
	}
	if pos.Y < 0 {
		return fmt.Errorf("grid_pos.y (%d) must be >= 0", pos.Y)
	}
	if pos.W < 1 || pos.W > DashboardGridColumns {
		return fmt.Errorf("grid_pos.w (%d) must be in 1..%d", pos.W, DashboardGridColumns)
	}
	if pos.X+pos.W > DashboardGridColumns {
		return fmt.Errorf("grid_pos.x + grid_pos.w (%d) exceeds %d columns", pos.X+pos.W, DashboardGridColumns)
	}
	if pos.H < 1 || pos.H > DashboardMaxPanelHeight {
		return fmt.Errorf("grid_pos.h (%d) must be in 1..%d", pos.H, DashboardMaxPanelHeight)
	}
	return nil
}

func validatePanelTarget(t *PanelTarget, seenRefs map[string]struct{}) error {
	if t.RefID == "" {
		return errors.New("ref_id is required")
	}
	if containsDisallowedControlChars(t.RefID) {
		return errors.New("ref_id contains disallowed control characters")
	}
	if _, dup := seenRefs[t.RefID]; dup {
		return fmt.Errorf("duplicate ref_id %q", t.RefID)
	}
	seenRefs[t.RefID] = struct{}{}

	switch t.Kind {
	case PanelTargetKindMetrics:
		if t.Expr == "" {
			return errors.New("metrics target requires non-empty expr")
		}
	case PanelTargetKindLogs:
		if t.Expr == "" && t.LogQuery == nil {
			return errors.New("logs target requires expr or log_query")
		}
	default:
		return fmt.Errorf("unsupported target kind %q", t.Kind)
	}

	switch t.Format {
	case "", "time_series", "table", "heatmap", "logs":
	default:
		return fmt.Errorf("unsupported target format %q", t.Format)
	}

	switch t.AxisSide {
	case "", "left", "right":
	default:
		return fmt.Errorf("unsupported target axis_side %q", t.AxisSide)
	}

	if t.LogQuery != nil {
		if err := validatePanelLogQuery(t.LogQuery); err != nil {
			return fmt.Errorf("log_query: %w", err)
		}
	}

	return nil
}

func validatePanelLogQuery(q *PanelLogQuery) error {
	switch q.Mode {
	case "stream", "histogram", "count", "top_stats":
	default:
		return fmt.Errorf("unsupported mode %q", q.Mode)
	}

	switch q.SourceType {
	case "", "syslog", "theia_backend", "all":
	default:
		return fmt.Errorf("unsupported source_type %q", q.SourceType)
	}

	switch q.GroupBy {
	case "", "topic", "severity", "device_id", "vendor":
	default:
		return fmt.Errorf("unsupported group_by %q", q.GroupBy)
	}

	if q.Limit < 0 {
		return fmt.Errorf("limit (%d) must be >= 0", q.Limit)
	}

	for i, topic := range q.Topics {
		if containsDisallowedControlChars(topic) {
			return fmt.Errorf("topics[%d] contains disallowed control characters", i)
		}
	}

	return nil
}

func validatePanelOptions(o *PanelOptions) error {
	if o.Decimals != nil && (*o.Decimals < 0 || *o.Decimals > 6) {
		return fmt.Errorf("decimals (%d) must be in 0..6", *o.Decimals)
	}
	if err := validateFiniteBounds("min", o.Min, "max", o.Max); err != nil {
		return err
	}

	switch o.DrawStyle {
	case "", "line", "bars", "points":
	default:
		return fmt.Errorf("unsupported draw_style %q", o.DrawStyle)
	}

	if o.BarAlignment < -1 || o.BarAlignment > 1 {
		return fmt.Errorf("bar_alignment (%d) must be -1, 0, or 1", o.BarAlignment)
	}

	switch o.Stacking {
	case "", "none", "normal", "percent":
	default:
		return fmt.Errorf("unsupported stacking %q", o.Stacking)
	}

	if o.FillOpacity != nil && (*o.FillOpacity < 0 || *o.FillOpacity > 100) {
		return fmt.Errorf("fill_opacity (%d) must be in 0..100", *o.FillOpacity)
	}
	if o.LineWidth != nil && (*o.LineWidth < 0 || *o.LineWidth > 10) {
		return fmt.Errorf("line_width (%d) must be in 0..10", *o.LineWidth)
	}

	if o.Legend != nil {
		switch o.Legend.Placement {
		case "", "bottom", "right":
		default:
			return fmt.Errorf("unsupported legend.placement %q", o.Legend.Placement)
		}
		switch o.Legend.DisplayMode {
		case "", "list", "table":
		default:
			return fmt.Errorf("unsupported legend.display_mode %q", o.Legend.DisplayMode)
		}
	}

	if o.Tooltip != nil {
		switch o.Tooltip.Mode {
		case "", "single", "multi", "none":
		default:
			return fmt.Errorf("unsupported tooltip.mode %q", o.Tooltip.Mode)
		}
		switch o.Tooltip.Sort {
		case "", "none", "asc", "desc":
		default:
			return fmt.Errorf("unsupported tooltip.sort %q", o.Tooltip.Sort)
		}
	}

	switch o.TextMode {
	case "", "auto", "value", "name", "value_and_name":
	default:
		return fmt.Errorf("unsupported text_mode %q", o.TextMode)
	}

	switch o.GraphMode {
	case "", "none", "area":
	default:
		return fmt.Errorf("unsupported graph_mode %q", o.GraphMode)
	}

	switch o.ReduceCalc {
	case "", "lastNotNull", "mean", "max", "min", "sum", "firstNotNull":
	default:
		return fmt.Errorf("unsupported reduce_calc %q", o.ReduceCalc)
	}

	if o.Thresholds != nil {
		if err := validatePanelThresholds(o.Thresholds); err != nil {
			return fmt.Errorf("thresholds: %w", err)
		}
	}

	if len(o.ValueMappings) > DashboardMaxValueMappings {
		return fmt.Errorf("value_mappings exceeds maximum of %d", DashboardMaxValueMappings)
	}
	for i := range o.ValueMappings {
		m := &o.ValueMappings[i]
		switch m.Type {
		case "value", "range", "regex", "special":
		default:
			return fmt.Errorf("value_mappings[%d]: unsupported type %q", i, m.Type)
		}
		if err := validateFiniteBounds("from", m.From, "to", m.To); err != nil {
			return fmt.Errorf("value_mappings[%d]: %w", i, err)
		}
	}

	if len(o.Transformations) > DashboardMaxTransformations {
		return fmt.Errorf("transformations exceeds maximum of %d", DashboardMaxTransformations)
	}
	for i := range o.Transformations {
		switch o.Transformations[i].ID {
		case "seriesToRows", "organize", "sortBy", "renameByRegex", "limit":
		default:
			return fmt.Errorf("transformations[%d]: unsupported id %q", i, o.Transformations[i].ID)
		}
	}

	switch o.BarOrientation {
	case "", "auto", "horizontal", "vertical":
	default:
		return fmt.Errorf("unsupported bar_orientation %q", o.BarOrientation)
	}

	switch o.BarDisplayMode {
	case "", "basic", "gradient", "lcd":
	default:
		return fmt.Errorf("unsupported bar_display_mode %q", o.BarDisplayMode)
	}

	if o.RowHeight != nil {
		if !isFiniteFloat(*o.RowHeight) || *o.RowHeight < 0.1 || *o.RowHeight > 1.0 {
			return fmt.Errorf("row_height must be a finite number in 0.1..1.0")
		}
	}

	if o.HeatmapScale != nil {
		switch o.HeatmapScale.Scale {
		case "", "linear", "exponential", "log":
		default:
			return fmt.Errorf("unsupported heatmap_scale.scale %q", o.HeatmapScale.Scale)
		}
		if o.HeatmapScale.Exponent != nil && !isFiniteFloat(*o.HeatmapScale.Exponent) {
			return errors.New("heatmap_scale.exponent must be finite")
		}
		if o.HeatmapScale.FilterLE != nil && !isFiniteFloat(*o.HeatmapScale.FilterLE) {
			return errors.New("heatmap_scale.filter_le must be finite")
		}
		if o.HeatmapScale.Steps != nil && *o.HeatmapScale.Steps < 1 {
			return fmt.Errorf("heatmap_scale.steps (%d) must be >= 1", *o.HeatmapScale.Steps)
		}
		if o.HeatmapScale.CellGap != nil && *o.HeatmapScale.CellGap < 0 {
			return fmt.Errorf("heatmap_scale.cell_gap (%d) must be >= 0", *o.HeatmapScale.CellGap)
		}
	}

	if o.LogsOptions != nil {
		switch o.LogsOptions.SortOrder {
		case "", "desc", "asc":
		default:
			return fmt.Errorf("unsupported logs_options.sort_order %q", o.LogsOptions.SortOrder)
		}
		if o.LogsOptions.PageSize != nil && *o.LogsOptions.PageSize < 1 {
			return fmt.Errorf("logs_options.page_size (%d) must be >= 1", *o.LogsOptions.PageSize)
		}
	}

	if o.LeftYAxis != nil {
		if err := validatePanelAxisOptions(o.LeftYAxis); err != nil {
			return fmt.Errorf("left_y_axis: %w", err)
		}
	}
	if o.RightYAxis != nil {
		if err := validatePanelAxisOptions(o.RightYAxis); err != nil {
			return fmt.Errorf("right_y_axis: %w", err)
		}
	}

	return nil
}

func validatePanelThresholds(t *PanelThresholds) error {
	switch t.Mode {
	case "", "absolute", "percentage":
	default:
		return fmt.Errorf("unsupported mode %q", t.Mode)
	}
	switch t.Style {
	case "", "off", "line", "area":
	default:
		return fmt.Errorf("unsupported style %q", t.Style)
	}
	if len(t.Steps) > DashboardMaxThresholds {
		return fmt.Errorf("steps exceeds maximum of %d", DashboardMaxThresholds)
	}
	for i, step := range t.Steps {
		if strings.TrimSpace(step.Color) == "" {
			return fmt.Errorf("steps[%d]: color is required", i)
		}
		if step.Value != nil && !isFiniteFloat(*step.Value) {
			return fmt.Errorf("steps[%d]: value must be finite", i)
		}
	}
	return nil
}

func validatePanelAxisOptions(a *PanelAxisOptions) error {
	if a.Decimals != nil && (*a.Decimals < 0 || *a.Decimals > 6) {
		return fmt.Errorf("decimals (%d) must be in 0..6", *a.Decimals)
	}
	return validateFiniteBounds("min", a.Min, "max", a.Max)
}

func validatePanelFieldOverride(ov *PanelFieldOverride) error {
	switch ov.Matcher.ID {
	case "byFrameRefID", "byName", "byRegexp":
	default:
		return fmt.Errorf("unsupported matcher.id %q", ov.Matcher.ID)
	}
	if strings.TrimSpace(ov.Matcher.Value) == "" {
		return errors.New("matcher.value is required")
	}
	switch ov.AxisSide {
	case "", "left", "right":
	default:
		return fmt.Errorf("unsupported axis_side %q", ov.AxisSide)
	}
	if ov.Decimals != nil && (*ov.Decimals < 0 || *ov.Decimals > 6) {
		return fmt.Errorf("decimals (%d) must be in 0..6", *ov.Decimals)
	}
	if ov.Thresholds != nil {
		if err := validatePanelThresholds(ov.Thresholds); err != nil {
			return fmt.Errorf("thresholds: %w", err)
		}
	}
	return nil
}

func validatePanelDrilldown(dd *PanelDrilldown) error {
	switch dd.TargetTab {
	case "", "dashboards", "logs", "metrics":
	default:
		return fmt.Errorf("unsupported target_tab %q", dd.TargetTab)
	}
	return nil
}

func validateFiniteBounds(minName string, minVal *float64, maxName string, maxVal *float64) error {
	if minVal != nil && !isFiniteFloat(*minVal) {
		return fmt.Errorf("%s must be finite", minName)
	}
	if maxVal != nil && !isFiniteFloat(*maxVal) {
		return fmt.Errorf("%s must be finite", maxName)
	}
	if minVal != nil && maxVal != nil && *minVal > *maxVal {
		return fmt.Errorf("%s (%v) must be <= %s (%v)", minName, *minVal, maxName, *maxVal)
	}
	return nil
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isValidSystemPermission(key string) bool {
	for _, perm := range SystemPermissions() {
		if perm.Key == key {
			return true
		}
	}
	return false
}
