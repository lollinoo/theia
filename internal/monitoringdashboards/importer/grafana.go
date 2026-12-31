package importer

// This file implements the best-effort Grafana dashboard JSON (schemaVersion >= 36)
// translator into domain.MonitoringDashboard, emitting structured ImportWarnings for
// every lossy conversion, normalization, or skipped construct and guaranteeing that
// the resulting dashboard passes domain.MonitoringDashboard.Validate().

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/lollinoo/theia/internal/domain"
)

const (
	grafanaMinRecommendedSchemaVersion = 36
	grafanaDefaultFolder               = "Imported"
	grafanaDefaultTitle                = "Imported Grafana Dashboard"
	grafanaComparisonEpsilon           = 0.000001
	grafanaMaxPanelNestingDepth        = 8
)

var (
	grafanaDSVarBracedRe      = regexp.MustCompile(`\$\{(DS_[A-Za-z0-9_]+)\}`)
	grafanaDSVarPlainRe       = regexp.MustCompile(`\$(DS_[A-Za-z0-9_]+)\b`)
	grafanaVarBracedSimpleRe  = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
	grafanaValidVarNameRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	grafanaComparisonMapRe    = regexp.MustCompile(`^\s*(>=|<=|>|<)\s*(-?\d+(?:\.\d+)?)\s*$`)
	grafanaUnitlessIntervalRe = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
)

// grafanaDashboard is the subset of Grafana dashboard JSON read by the translator.
type grafanaDashboard struct {
	UID           string             `json:"uid"`
	Title         string             `json:"title"`
	Description   string             `json:"description"`
	Tags          []string           `json:"tags"`
	SchemaVersion int                `json:"schemaVersion"`
	Timezone      string             `json:"timezone"`
	Refresh       json.RawMessage    `json:"refresh"`
	Time          grafanaTimeRange   `json:"time"`
	Timepicker    grafanaTimepicker  `json:"timepicker"`
	Links         []json.RawMessage  `json:"links"`
	Annotations   grafanaAnnotations `json:"annotations"`
	Inputs        []grafanaInput     `json:"__inputs"`
	Templating    grafanaTemplating  `json:"templating"`
	Panels        []grafanaPanel     `json:"panels"`
	Rows          []json.RawMessage  `json:"rows"`
}

type grafanaTimeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type grafanaTimepicker struct {
	RefreshIntervals []string `json:"refresh_intervals"`
}

type grafanaAnnotations struct {
	List []grafanaAnnotation `json:"list"`
}

type grafanaAnnotation struct {
	BuiltIn    int             `json:"builtIn"`
	Name       string          `json:"name"`
	Datasource json.RawMessage `json:"datasource"`
}

type grafanaInput struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Type        string `json:"type"`
	PluginID    string `json:"pluginId"`
	PluginName  string `json:"pluginName"`
}

type grafanaTemplating struct {
	List []grafanaVariable `json:"list"`
}

type grafanaVariable struct {
	Name       string                  `json:"name"`
	Label      string                  `json:"label"`
	Type       string                  `json:"type"`
	Datasource json.RawMessage         `json:"datasource"`
	Query      json.RawMessage         `json:"query"`
	Definition string                  `json:"definition"`
	Current    grafanaVariableCurrent  `json:"current"`
	Options    []grafanaVariableOption `json:"options"`
	Multi      bool                    `json:"multi"`
	IncludeAll bool                    `json:"includeAll"`
	AllValue   string                  `json:"allValue"`
	Hide       int                     `json:"hide"`
	Refresh    int                     `json:"refresh"`
}

type grafanaVariableCurrent struct {
	Text  json.RawMessage `json:"text"`
	Value json.RawMessage `json:"value"`
}

type grafanaVariableOption struct {
	Text  json.RawMessage `json:"text"`
	Value json.RawMessage `json:"value"`
}

type grafanaPanel struct {
	ID              int                     `json:"id"`
	Type            string                  `json:"type"`
	Title           string                  `json:"title"`
	Description     string                  `json:"description"`
	Collapsed       bool                    `json:"collapsed"`
	GridPos         grafanaGridPos          `json:"gridPos"`
	Datasource      json.RawMessage         `json:"datasource"`
	Interval        string                  `json:"interval"`
	Targets         []grafanaTarget         `json:"targets"`
	FieldConfig     grafanaFieldConfig      `json:"fieldConfig"`
	Options         grafanaPanelOptions     `json:"options"`
	Transformations []grafanaTransformation `json:"transformations"`
	Links           []json.RawMessage       `json:"links"`
	Panels          []grafanaPanel          `json:"panels"`
}

type grafanaGridPos struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

type grafanaTarget struct {
	RefID        string          `json:"refId"`
	Datasource   json.RawMessage `json:"datasource"`
	Expr         string          `json:"expr"`
	Instant      bool            `json:"instant"`
	QueryType    string          `json:"queryType"`
	Format       string          `json:"format"`
	LegendFormat string          `json:"legendFormat"`
	Interval     string          `json:"interval"`
	Exemplar     bool            `json:"exemplar"`
	Hide         bool            `json:"hide"`
}

type grafanaFieldConfig struct {
	Defaults  grafanaFieldDefaults `json:"defaults"`
	Overrides []grafanaOverride    `json:"overrides"`
}

type grafanaFieldDefaults struct {
	Unit       string                 `json:"unit"`
	Decimals   *int                   `json:"decimals"`
	Min        *float64               `json:"min"`
	Max        *float64               `json:"max"`
	NoValue    string                 `json:"noValue"`
	Color      *grafanaColorConfig    `json:"color"`
	Thresholds *grafanaThresholds     `json:"thresholds"`
	Mappings   []grafanaValueMapping  `json:"mappings"`
	Custom     *grafanaFieldCustomCfg `json:"custom"`
}

type grafanaColorConfig struct {
	Mode       string `json:"mode"`
	FixedColor string `json:"fixedColor"`
}

type grafanaThresholds struct {
	Mode  string                 `json:"mode"`
	Steps []grafanaThresholdStep `json:"steps"`
}

type grafanaThresholdStep struct {
	Value *float64 `json:"value"`
	Color string   `json:"color"`
}

type grafanaValueMapping struct {
	Type    string          `json:"type"`
	Options json.RawMessage `json:"options"`
}

type grafanaFieldCustomCfg struct {
	DrawStyle         string                   `json:"drawStyle"`
	BarAlignment      int                      `json:"barAlignment"`
	Stacking          *grafanaStackingCfg      `json:"stacking"`
	FillOpacity       *int                     `json:"fillOpacity"`
	LineWidth         *int                     `json:"lineWidth"`
	SpanNulls         json.RawMessage          `json:"spanNulls"`
	AxisPlacement     string                   `json:"axisPlacement"`
	AxisLabel         string                   `json:"axisLabel"`
	ThresholdsStyle   *grafanaThresholdsStyle  `json:"thresholdsStyle"`
	LineInterpolation string                   `json:"lineInterpolation"`
	ShowPoints        string                   `json:"showPoints"`
	GradientMode      string                   `json:"gradientMode"`
}

type grafanaStackingCfg struct {
	Mode string `json:"mode"`
}

type grafanaThresholdsStyle struct {
	Mode string `json:"mode"`
}

type grafanaOverride struct {
	Matcher    grafanaOverrideMatcher    `json:"matcher"`
	Properties []grafanaOverrideProperty `json:"properties"`
}

type grafanaOverrideMatcher struct {
	ID      string          `json:"id"`
	Options json.RawMessage `json:"options"`
}

type grafanaOverrideProperty struct {
	ID    string          `json:"id"`
	Value json.RawMessage `json:"value"`
}

type grafanaPanelOptions struct {
	Legend        *grafanaLegendOptions  `json:"legend"`
	Tooltip       *grafanaTooltipOptions `json:"tooltip"`
	ReduceOptions *grafanaReduceOptions  `json:"reduceOptions"`
	TextMode      string                 `json:"textMode"`
	GraphMode     string                 `json:"graphMode"`
	Orientation   string                 `json:"orientation"`
	DisplayMode   string                 `json:"displayMode"`
	ShowUnfilled  *bool                  `json:"showUnfilled"`
	MergeValues   *bool                  `json:"mergeValues"`
	RowHeight     *float64               `json:"rowHeight"`
	Stacking      string                 `json:"stacking"`

	// Heatmap options
	Color        *grafanaHeatmapColor  `json:"color"`
	CellGap      *int                  `json:"cellGap"`
	FilterValues *grafanaFilterValues  `json:"filterValues"`
	Exemplars    json.RawMessage       `json:"exemplars"`

	// BarChart options (warn-only when set)
	BarWidth   *float64 `json:"barWidth"`
	GroupWidth *float64 `json:"groupWidth"`
	BarRadius  *float64 `json:"barRadius"`

	// Logs options
	ShowTime                *bool  `json:"showTime"`
	ShowLabels              *bool  `json:"showLabels"`
	WrapLogMessage          *bool  `json:"wrapLogMessage"`
	EnableLogDetails        *bool  `json:"enableLogDetails"`
	SortOrder               string `json:"sortOrder"`
	DedupStrategy           string `json:"dedupStrategy"`
	EnableInfiniteScrolling *bool  `json:"enableInfiniteScrolling"`
	PrettifyLogMessage      *bool  `json:"prettifyLogMessage"`
	ShowCommonLabels        *bool  `json:"showCommonLabels"`
	ShowControls            *bool  `json:"showControls"`
	UnwrappedColumns        *bool  `json:"unwrappedColumns"`
}

type grafanaLegendOptions struct {
	ShowLegend  *bool    `json:"showLegend"`
	Show        *bool    `json:"show"`
	Placement   string   `json:"placement"`
	DisplayMode string   `json:"displayMode"`
	Calcs       []string `json:"calcs"`
}

type grafanaTooltipOptions struct {
	Mode string `json:"mode"`
	Sort string `json:"sort"`
}

type grafanaReduceOptions struct {
	Calcs []string `json:"calcs"`
}

type grafanaHeatmapColor struct {
	Scale    string   `json:"scale"`
	Exponent *float64 `json:"exponent"`
	Steps    *int     `json:"steps"`
	Scheme   string   `json:"scheme"`
}

type grafanaFilterValues struct {
	LE *float64 `json:"le"`
}

type grafanaTransformation struct {
	ID      string         `json:"id"`
	Options map[string]any `json:"options"`
}

type grafanaImporter struct {
	warnings      []ImportWarning
	dsVarKinds    map[string]domain.DatasourceKind
	seenPanelIDs  map[string]int
	panelsSkipped int
}

func (g *grafanaImporter) warn(code, path, panelID, panelTitle, msg string) {
	g.warnings = append(g.warnings, ImportWarning{
		Code:       code,
		Path:       path,
		PanelID:    panelID,
		PanelTitle: panelTitle,
		Message:    msg,
	})
}

func importGrafanaDashboard(raw []byte, opts ImportOptions) (*ImportResult, error) {
	var src grafanaDashboard
	if err := json.Unmarshal(raw, &src); err != nil {
		return nil, &ImportError{
			Code:    "invalid_import_json",
			Message: fmt.Sprintf("invalid Grafana dashboard JSON: %v", err),
		}
	}

	g := &grafanaImporter{
		warnings:     []ImportWarning{},
		dsVarKinds:   make(map[string]domain.DatasourceKind),
		seenPanelIDs: make(map[string]int),
	}

	// 1. Schema version and legacy rows checks.
	var schemaVersionPtr *int
	if src.SchemaVersion <= 0 {
		g.warn("grafana_schema_version_missing", "schemaVersion", "", "",
			"Grafana schemaVersion is missing; proceeding with best-effort translation")
	} else {
		sv := src.SchemaVersion
		schemaVersionPtr = &sv
		if sv < grafanaMinRecommendedSchemaVersion {
			g.warn("grafana_schema_version_legacy", "schemaVersion", "", "",
				fmt.Sprintf("Grafana schemaVersion %d is older than recommended minimum %d; some fields may not translate accurately", sv, grafanaMinRecommendedSchemaVersion))
		}
	}
	if len(src.Rows) > 0 && len(src.Panels) == 0 {
		g.warn("legacy_rows_unsupported", "rows", "", "",
			"Pre-v5 Grafana top-level rows[] layout is not supported; convert the dashboard in Grafana before importing")
	}

	// 2. Dashboard metadata.
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = src.Title
	}
	title = stripSingleLineControlChars(title)
	if title == "" {
		title = grafanaDefaultTitle
	}
	if truncated, ok := truncateRunes(title, domain.DashboardMaxTitleLength); ok {
		title = truncated
		g.warn("field_truncated", "title", "", "",
			fmt.Sprintf("Dashboard title truncated to %d characters", domain.DashboardMaxTitleLength))
	}

	description := strings.TrimSpace(stripNUL(src.Description))
	if truncated, ok := truncateRunes(description, domain.DashboardMaxDescriptionLength); ok {
		description = truncated
		g.warn("field_truncated", "description", "", "",
			fmt.Sprintf("Dashboard description truncated to %d characters", domain.DashboardMaxDescriptionLength))
	}

	folder := stripSingleLineControlChars(opts.Folder)
	if folder == "" {
		folder = grafanaDefaultFolder
	}
	if truncated, ok := truncateRunes(folder, domain.DashboardMaxFolderLength); ok {
		folder = truncated
		g.warn("field_truncated", "folder", "", "",
			fmt.Sprintf("Dashboard folder truncated to %d characters", domain.DashboardMaxFolderLength))
	}

	tags := g.translateTags(src.Tags)

	var uid string
	if explicitUID := strings.TrimSpace(opts.UID); explicitUID != "" {
		uid = explicitUID
	} else {
		var uidWarnings []ImportWarning
		uid, uidWarnings = sanitizeImportedUID(src.UID, title, false)
		g.warnings = append(g.warnings, uidWarnings...)
	}

	// 3. Time range, refresh, timezone, and unsupported dashboard-level features.
	timeFrom := stripSingleLineControlChars(src.Time.From)
	if timeFrom == "" {
		timeFrom = domain.DashboardDefaultTimeFrom
	}
	timeTo := stripSingleLineControlChars(src.Time.To)
	if timeTo == "" {
		timeTo = domain.DashboardDefaultTimeTo
	}

	refresh := g.translateRefresh(src.Refresh)
	timezone := g.translateTimezone(src.Timezone)

	if len(src.Links) > 0 {
		g.warn("unsupported_dashboard_links", "links", "", "",
			fmt.Sprintf("Skipped %d Grafana dashboard link(s); dashboard links are not imported", len(src.Links)))
	}
	customAnnotations := countNonBuiltinAnnotations(src.Annotations.List)
	if customAnnotations > 0 {
		g.warn("unsupported_annotations", "annotations.list", "", "",
			fmt.Sprintf("Skipped %d custom Grafana annotation query/queries", customAnnotations))
	}
	g.checkTimepickerRefreshIntervals(src.Timepicker.RefreshIntervals)

	// 4. Variables + __inputs / ${DS_*} datasource synthesis.
	variables := g.translateVariables(&src)

	// 5. Recursive row flattening & panel translation.
	panels := g.translatePanels(src.Panels)

	dash := domain.MonitoringDashboard{
		UID:            uid,
		Title:          title,
		Description:    description,
		Folder:         folder,
		Tags:           tags,
		IsBuiltin:      false,
		BuiltinVersion: 0,
		SchemaVersion:  domain.DashboardCurrentSchemaVersion,
		Spec: domain.DashboardSpec{
			TimeRange: domain.DashboardTimeRange{
				From: timeFrom,
				To:   timeTo,
			},
			Refresh:   refresh,
			Timezone:  timezone,
			Variables: variables,
			Panels:    panels,
		},
	}

	dash.Normalize()
	if err := dash.Validate(); err != nil {
		return nil, &ImportError{
			Code:    "invalid_request",
			Message: err.Error(),
		}
	}

	return &ImportResult{
		SourceFormat:         SourceFormatGrafana,
		GrafanaSchemaVersion: schemaVersionPtr,
		Dashboard:            dash,
		Summary:              computeImportSummary(dash.Spec.Panels, dash.Spec.Variables, g.panelsSkipped),
		Warnings:             g.warnings,
	}, nil
}

func (g *grafanaImporter) translateTags(rawTags []string) []string {
	out := make([]string, 0, len(rawTags))
	seen := make(map[string]struct{}, len(rawTags))
	for i, raw := range rawTags {
		tag := strings.ToLower(stripSingleLineControlChars(raw))
		if tag == "" {
			continue
		}
		if truncated, ok := truncateRunes(tag, domain.DashboardMaxTagLength); ok {
			tag = truncated
			g.warn("field_truncated", fmt.Sprintf("tags[%d]", i), "", "",
				fmt.Sprintf("Tag truncated to %d characters", domain.DashboardMaxTagLength))
		}
		if _, dup := seen[tag]; dup {
			continue
		}
		if len(out) >= domain.DashboardMaxTags {
			g.warn("tag_limit_exceeded", fmt.Sprintf("tags[%d]", i), "", "",
				fmt.Sprintf("Dashboard tag limit (%d) reached; skipping remaining tags", domain.DashboardMaxTags))
			break
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	return out
}

func (g *grafanaImporter) translateRefresh(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("false")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		g.warn("unsupported_refresh_interval", "refresh", "", "",
			"Unsupported non-string Grafana refresh value; defaulting to auto-refresh off")
		return ""
	}
	s = strings.TrimSpace(s)
	if isAllowedRefreshInterval(s) {
		return s
	}
	g.warn("unsupported_refresh_interval", "refresh", "", "",
		fmt.Sprintf("Unsupported Grafana refresh interval %q; defaulting to off", s))
	return ""
}

func isAllowedRefreshInterval(v string) bool {
	switch v {
	case "", "5s", "10s", "15s", "30s", "1m", "5m", "15m", "30m", "1h":
		return true
	default:
		return false
	}
}

func (g *grafanaImporter) translateTimezone(tz string) string {
	switch strings.ToLower(strings.TrimSpace(tz)) {
	case "", "browser":
		return "browser"
	case "utc":
		return "utc"
	default:
		g.warn("unsupported_timezone", "timezone", "", "",
			fmt.Sprintf("Unsupported Grafana timezone %q; defaulting to browser", tz))
		return "browser"
	}
}

func countNonBuiltinAnnotations(list []grafanaAnnotation) int {
	count := 0
	for _, ann := range list {
		if ann.BuiltIn == 1 {
			continue
		}
		_, dsUID := parseGrafanaDatasourceRef(ann.Datasource)
		if dsUID == "-- Grafana --" || dsUID == "grafana" {
			continue
		}
		count++
	}
	return count
}

func (g *grafanaImporter) checkTimepickerRefreshIntervals(intervals []string) {
	if len(intervals) == 0 {
		return
	}
	var unsupported []string
	for _, iv := range intervals {
		iv = strings.TrimSpace(iv)
		if iv != "" && !isAllowedRefreshInterval(iv) {
			unsupported = append(unsupported, iv)
		}
	}
	if len(unsupported) > 0 {
		g.warn("unsupported_refresh_intervals", "timepicker.refresh_intervals", "", "",
			fmt.Sprintf("Ignored unsupported Grafana timepicker refresh_intervals: %s", strings.Join(unsupported, ", ")))
	}
}

// --- Variables & __inputs / ${DS_*} synthesis ---

func (g *grafanaImporter) translateVariables(src *grafanaDashboard) []domain.DashboardVariable {
	// Index __inputs datasource definitions and referenced ${DS_*} variables.
	inputDSByName := make(map[string]grafanaInput)
	inputOrder := make([]string, 0, len(src.Inputs))
	for _, inp := range src.Inputs {
		if !strings.EqualFold(inp.Type, "datasource") || !grafanaValidVarNameRe.MatchString(inp.Name) {
			continue
		}
		if _, exists := inputDSByName[inp.Name]; !exists {
			inputDSByName[inp.Name] = inp
			inputOrder = append(inputOrder, inp.Name)
		}
	}

	referencedDS := make(map[string]domain.DatasourceKind)
	var referencedOrder []string
	recordDSRef := func(dsType, dsUID string) {
		kind, ok := mapGrafanaDatasourcePlugin(dsType)
		for _, name := range extractDSVarNames(dsUID) {
			if _, seen := referencedDS[name]; !seen {
				referencedOrder = append(referencedOrder, name)
			}
			if ok && referencedDS[name] == "" {
				referencedDS[name] = kind
			}
		}
	}
	var walkPanelDS func(panels []grafanaPanel, depth int)
	walkPanelDS = func(panels []grafanaPanel, depth int) {
		for i := range panels {
			p := &panels[i]
			recordDSRef(parseGrafanaDatasourceRef(p.Datasource))
			for j := range p.Targets {
				recordDSRef(parseGrafanaDatasourceRef(p.Targets[j].Datasource))
			}
			if len(p.Panels) > 0 && strings.EqualFold(strings.TrimSpace(p.Type), "row") && depth < grafanaMaxPanelNestingDepth {
				walkPanelDS(p.Panels, depth+1)
			}
		}
	}
	walkPanelDS(src.Panels, 0)
	for i := range src.Templating.List {
		recordDSRef(parseGrafanaDatasourceRef(src.Templating.List[i].Datasource))
	}

	// Pre-populate dsVarKinds from __inputs so query variables can infer kind.
	for _, name := range inputOrder {
		if kind, ok := mapGrafanaDatasourcePlugin(inputDSByName[name].PluginID); ok {
			g.dsVarKinds[name] = kind
		}
	}
	for name, kind := range referencedDS {
		if kind != "" && g.dsVarKinds[name] == "" {
			g.dsVarKinds[name] = kind
		}
	}

	// Translate templating.list[].
	vars := make([]domain.DashboardVariable, 0, len(src.Templating.List)+len(inputOrder))
	seenNames := make(map[string]struct{}, len(src.Templating.List))
	for i, gv := range src.Templating.List {
		path := fmt.Sprintf("templating.list[%d]", i)
		name := strings.TrimSpace(gv.Name)
		if !grafanaValidVarNameRe.MatchString(name) {
			g.warn("invalid_variable_name", path, "", "",
				fmt.Sprintf("Skipped Grafana variable with invalid name %q", gv.Name))
			continue
		}
		if _, dup := seenNames[name]; dup {
			g.warn("duplicate_variable_name", path, "", "",
				fmt.Sprintf("Skipped duplicate Grafana variable %q", name))
			continue
		}
		if len(vars) >= domain.DashboardMaxVariables {
			g.warn("variable_limit_exceeded", path, "", "",
				fmt.Sprintf("Variable limit (%d) reached; skipping remaining variables", domain.DashboardMaxVariables))
			break
		}

		translated, ok := g.translateOneVariable(gv, path)
		if !ok {
			continue
		}
		seenNames[name] = struct{}{}
		if translated.Type == domain.DashboardVariableTypeDatasource && translated.DatasourceKind != "" {
			g.dsVarKinds[name] = translated.DatasourceKind
		}
		vars = append(vars, translated)
	}

	// Synthesize missing datasource variables from __inputs and ${DS_*} references.
	var synthesized []domain.DashboardVariable
	for idx, name := range inputOrder {
		if _, exists := seenNames[name]; exists {
			continue
		}
		if len(vars)+len(synthesized) >= domain.DashboardMaxVariables {
			g.warn("variable_limit_exceeded", fmt.Sprintf("__inputs[%d]", idx), "", "",
				fmt.Sprintf("Variable limit (%d) reached; could not synthesize datasource variable %q", domain.DashboardMaxVariables, name))
			break
		}
		inp := inputDSByName[name]
		kind, ok := mapGrafanaDatasourcePlugin(inp.PluginID)
		if !ok {
			kind = domain.DatasourceKindMetrics
			g.warn("unknown_datasource_plugin", fmt.Sprintf("__inputs[%d]", idx), "", "",
				fmt.Sprintf("Unknown Grafana datasource plugin %q for __inputs %q; defaulting to metrics", inp.PluginID, name))
		}
		label := stripSingleLineControlChars(inp.Label)
		if label == "" {
			label = name
		}
		g.dsVarKinds[name] = kind
		seenNames[name] = struct{}{}
		synthesized = append(synthesized, domain.DashboardVariable{
			Name:           name,
			Label:          label,
			Type:           domain.DashboardVariableTypeDatasource,
			DatasourceKind: kind,
		})
		g.warn("synthesized_datasource_variable", fmt.Sprintf("__inputs[%d]", idx), "", "",
			fmt.Sprintf("Synthesized datasource variable %s (%s) from Grafana __inputs", name, kind))
	}

	for _, name := range referencedOrder {
		if _, exists := seenNames[name]; exists {
			continue
		}
		if len(vars)+len(synthesized) >= domain.DashboardMaxVariables {
			break
		}
		kind := referencedDS[name]
		if kind == "" {
			kind = inferDatasourceKindFromName(name)
		}
		g.dsVarKinds[name] = kind
		seenNames[name] = struct{}{}
		synthesized = append(synthesized, domain.DashboardVariable{
			Name:           name,
			Label:          name,
			Type:           domain.DashboardVariableTypeDatasource,
			DatasourceKind: kind,
		})
		g.warn("synthesized_datasource_variable", "__inputs", "", "",
			fmt.Sprintf("Synthesized datasource variable %s (%s) from panel/variable reference", name, kind))
	}

	if len(synthesized) > 0 {
		vars = append(synthesized, vars...)
	}
	return vars
}

func (g *grafanaImporter) translateOneVariable(gv grafanaVariable, path string) (domain.DashboardVariable, bool) {
	v := domain.DashboardVariable{
		Name:                strings.TrimSpace(gv.Name),
		Label:               stripSingleLineControlChars(gv.Label),
		Multi:               gv.Multi,
		IncludeAll:          gv.IncludeAll,
		AllValue:            gv.AllValue,
		DefaultValue:        parseGrafanaCurrentValue(gv.Current.Value),
		Hide:                gv.Hide == 2,
		RefreshOnTimeChange: gv.Refresh == 2,
	}

	vType := strings.ToLower(strings.TrimSpace(gv.Type))
	switch vType {
	case "datasource":
		v.Type = domain.DashboardVariableTypeDatasource
		// Clear instance-local Grafana datasource UIDs (e.g. "PBFA97CFB590B2093") so Theia
		// falls back to its configured default datasource instead of 404ing on open.
		v.DefaultValue = ""
		pluginID := parseGrafanaQueryString(gv.Query)
		kind, ok := mapGrafanaDatasourcePlugin(pluginID)
		if !ok {
			kind = inferDatasourceKindFromName(v.Name)
			g.warn("unknown_datasource_plugin", path, "", "",
				fmt.Sprintf("Unknown Grafana datasource plugin %q for variable %q; defaulting to %s", pluginID, v.Name, kind))
		}
		v.DatasourceKind = kind
		return v, true

	case "query":
		v.Type = domain.DashboardVariableTypeQuery
		dsType, dsUID := parseGrafanaDatasourceRef(gv.Datasource)
		v.DatasourceUID = normalizeSimpleVarRef(dsUID)
		if kind, ok := mapGrafanaDatasourcePlugin(dsType); ok {
			v.DatasourceKind = kind
		} else if kind := g.lookupDSVarKind(dsUID); kind != "" {
			v.DatasourceKind = kind
		}
		queryStr, isLokiObj := parseGrafanaVariableQuery(gv.Query, gv.Definition)
		v.Query = queryStr
		if isLokiObj {
			if v.DatasourceKind == "" {
				v.DatasourceKind = domain.DatasourceKindLogs
			}
			g.warn("loki_variable_query_translated", path, "", "",
				fmt.Sprintf("Translated Loki variable query object for %q into %q", v.Name, queryStr))
		}
		return v, true

	case "custom":
		v.Type = domain.DashboardVariableTypeCustom
		v.Options = parseGrafanaCustomOptions(gv.Options, parseGrafanaQueryString(gv.Query))
		return v, true

	case "textbox":
		v.Type = domain.DashboardVariableTypeTextbox
		if v.DefaultValue == "" {
			v.DefaultValue = parseGrafanaQueryString(gv.Query)
		}
		if strings.Contains(v.DefaultValue, "__never_match_mikrotik_logs__") {
			g.warn("sentinel_variable_value", path, "", "",
				fmt.Sprintf("Variable %q uses Grafana exclusion sentinel __never_match_mikrotik_logs__; preserved for raw LogQL compatibility", v.Name))
		}
		return v, true

	case "interval":
		v.Type = domain.DashboardVariableTypeCustom
		v.Options = parseGrafanaCustomOptions(gv.Options, parseGrafanaQueryString(gv.Query))
		g.warn("variable_type_approximated", path, "", "",
			fmt.Sprintf("Approximated Grafana interval variable %q as a custom variable", v.Name))
		return v, true

	case "constant":
		v.Type = domain.DashboardVariableTypeTextbox
		v.Hide = true
		if v.DefaultValue == "" {
			v.DefaultValue = parseGrafanaQueryString(gv.Query)
		}
		g.warn("variable_type_approximated", path, "", "",
			fmt.Sprintf("Approximated Grafana constant variable %q as a hidden textbox variable", v.Name))
		return v, true

	default:
		g.warn("unsupported_variable_type", path, "", "",
			fmt.Sprintf("Skipped unsupported Grafana variable %q of type %q", v.Name, gv.Type))
		return domain.DashboardVariable{}, false
	}
}

func (g *grafanaImporter) lookupDSVarKind(dsUID string) domain.DatasourceKind {
	for _, name := range extractDSVarNames(dsUID) {
		if kind, ok := g.dsVarKinds[name]; ok && kind != "" {
			return kind
		}
	}
	if normalized := normalizeSimpleVarRef(dsUID); strings.HasPrefix(normalized, "$") {
		name := strings.TrimPrefix(normalized, "$")
		if kind, ok := g.dsVarKinds[name]; ok && kind != "" {
			return kind
		}
	}
	return ""
}

func isGrafanaBuiltinDatasourceSentinel(uid string) bool {
	switch strings.ToLower(strings.TrimSpace(uid)) {
	case "-- mixed --", "-- grafana --", "grafana":
		return true
	default:
		return false
	}
}

func mapGrafanaDatasourcePlugin(plugin string) (domain.DatasourceKind, bool) {
	switch strings.ToLower(strings.TrimSpace(plugin)) {
	case "prometheus", "victoriametrics", "victoriametrics-metrics-datasource", "metrics":
		return domain.DatasourceKindMetrics, true
	case "loki", "victorialogs", "victoriametrics-logs-datasource", "logs":
		return domain.DatasourceKindLogs, true
	default:
		return "", false
	}
}

func inferDatasourceKindFromName(name string) domain.DatasourceKind {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "loki") || strings.Contains(lower, "log") {
		return domain.DatasourceKindLogs
	}
	return domain.DatasourceKindMetrics
}

func parseGrafanaDatasourceRef(raw json.RawMessage) (dsType, dsUID string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return "", strings.TrimSpace(s)
		}
		return "", ""
	}
	if trimmed[0] == '{' {
		var obj struct {
			Type string `json:"type"`
			UID  string `json:"uid"`
		}
		if err := json.Unmarshal(trimmed, &obj); err == nil {
			return strings.TrimSpace(obj.Type), strings.TrimSpace(obj.UID)
		}
	}
	return "", ""
}

func normalizeSimpleVarRef(s string) string {
	s = strings.TrimSpace(s)
	if m := grafanaVarBracedSimpleRe.FindStringSubmatch(s); len(m) == 2 {
		return "$" + m[1]
	}
	return s
}

func extractDSVarNames(s string) []string {
	var names []string
	seen := make(map[string]struct{})
	for _, m := range grafanaDSVarBracedRe.FindAllStringSubmatch(s, -1) {
		if _, ok := seen[m[1]]; !ok {
			seen[m[1]] = struct{}{}
			names = append(names, m[1])
		}
	}
	for _, m := range grafanaDSVarPlainRe.FindAllStringSubmatch(s, -1) {
		if _, ok := seen[m[1]]; !ok {
			seen[m[1]] = struct{}{}
			names = append(names, m[1])
		}
	}
	return names
}

func parseGrafanaCurrentValue(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return normalizeAllSentinel(s)
		}
		return ""
	}
	if trimmed[0] == '[' {
		var arr []string
		if err := json.Unmarshal(trimmed, &arr); err == nil {
			for _, item := range arr {
				if strings.TrimSpace(item) == "$__all" {
					return "__all__"
				}
			}
			for _, item := range arr {
				if strings.TrimSpace(item) != "" {
					return normalizeAllSentinel(item)
				}
			}
		}
	}
	return ""
}

func parseGrafanaQueryString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func parseGrafanaVariableQuery(raw json.RawMessage, definition string) (query string, isLokiObj bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return strings.TrimSpace(definition), false
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return strings.TrimSpace(s), false
		}
	}
	if trimmed[0] == '{' {
		var obj struct {
			Query  string `json:"query"`
			Label  string `json:"label"`
			Stream string `json:"stream"`
		}
		if err := json.Unmarshal(trimmed, &obj); err == nil {
			if strings.TrimSpace(obj.Query) != "" {
				return strings.TrimSpace(obj.Query), false
			}
			if label := strings.TrimSpace(obj.Label); label != "" {
				if stream := strings.TrimSpace(obj.Stream); stream != "" {
					return fmt.Sprintf("label_values(%s, %s)", stream, label), true
				}
				return fmt.Sprintf("label_values(%s)", label), true
			}
		}
	}
	return strings.TrimSpace(definition), false
}

func parseGrafanaCustomOptions(opts []grafanaVariableOption, csvQuery string) []domain.VariableOption {
	if len(opts) > 0 {
		out := make([]domain.VariableOption, 0, len(opts))
		for _, opt := range opts {
			val := rawScalarString(opt.Value)
			if val == "" || val == "$__all" {
				continue
			}
			lbl := rawScalarString(opt.Text)
			if lbl == "" {
				lbl = val
			}
			out = append(out, domain.VariableOption{Label: lbl, Value: val})
		}
		if len(out) > 0 {
			return out
		}
	}

	if strings.TrimSpace(csvQuery) == "" {
		return nil
	}
	parts := strings.Split(csvQuery, ",")
	out := make([]domain.VariableOption, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if idx := strings.Index(part, ":"); idx > 0 {
			lbl := strings.TrimSpace(part[:idx])
			val := strings.TrimSpace(part[idx+1:])
			if val != "" {
				if lbl == "" {
					lbl = val
				}
				out = append(out, domain.VariableOption{Label: lbl, Value: val})
				continue
			}
		}
		out = append(out, domain.VariableOption{Label: part, Value: part})
	}
	return out
}

func rawScalarString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	return strings.TrimSpace(string(trimmed))
}

// --- Recursive Row Flattening & Panels ---

func (g *grafanaImporter) translatePanels(srcPanels []grafanaPanel) []domain.DashboardPanel {
	out := make([]domain.DashboardPanel, 0, len(srcPanels))
	g.flattenPanels(srcPanels, "panels", 0, 0, &out)
	return out
}

func (g *grafanaImporter) flattenPanels(srcPanels []grafanaPanel, basePath string, baseYShift, depth int, out *[]domain.DashboardPanel) int {
	yShift := baseYShift
	maxBottomY := 0

	for i := range srcPanels {
		gp := &srcPanels[i]
		path := fmt.Sprintf("%s[%d]", basePath, i)
		pType := strings.ToLower(strings.TrimSpace(gp.Type))
		pTitle := stripSingleLineControlChars(gp.Title)
		panelID := g.allocatePanelID(gp.ID, len(*out)+1, path, pTitle)

		if pType == "row" {
			rowY := gp.GridPos.Y + yShift
			if rowY < 0 {
				rowY = 0
			}
			if len(*out) >= domain.DashboardMaxPanels {
				g.warn("panel_limit_exceeded", path, panelID, pTitle,
					fmt.Sprintf("Panel limit (%d) reached; skipping row %q and any nested children", domain.DashboardMaxPanels, pTitle))
				g.countSkippedNonRows(gp.Panels, depth+1)
				continue
			}
			rowPanel := domain.DashboardPanel{
				ID:          panelID,
				Type:        domain.DashboardPanelTypeRow,
				Title:       pTitle,
				Description: strings.TrimSpace(stripNUL(gp.Description)),
				Collapsed:   gp.Collapsed,
				GridPos:     domain.PanelGridPos{X: 0, Y: rowY, W: domain.DashboardGridColumns, H: 1},
			}
			*out = append(*out, rowPanel)
			if rowY+1 > maxBottomY {
				maxBottomY = rowY + 1
			}

			// Flatten nested panels inside collapsed Grafana rows.
			if len(gp.Panels) > 0 {
				if depth >= grafanaMaxPanelNestingDepth {
					g.warn("panel_nesting_depth_exceeded", path+".panels", panelID, pTitle,
						fmt.Sprintf("Maximum panel nesting depth (%d) reached; skipping nested panels in row %q", grafanaMaxPanelNestingDepth, pTitle))
					g.countSkippedNonRows(gp.Panels, depth+1)
					continue
				}
				minChildY := gp.Panels[0].GridPos.Y
				for j := 1; j < len(gp.Panels); j++ {
					if gp.Panels[j].GridPos.Y < minChildY {
						minChildY = gp.Panels[j].GridPos.Y
					}
				}
				// Always normalize nested children directly below their parent row so pre-collapse
				// absolute gridPos.y values across multiple collapsed rows never compound blank gaps.
				childShift := (rowY + 1) - minChildY
				nestedBottom := g.flattenPanels(gp.Panels, path+".panels", childShift, depth+1, out)
				if nestedBottom > maxBottomY {
					maxBottomY = nestedBottom
				}
				// Shift subsequent top-level siblings downward if flattened children extend past them.
				if i+1 < len(srcPanels) {
					nextY := srcPanels[i+1].GridPos.Y + yShift
					if nestedBottom > nextY {
						yShift += nestedBottom - nextY
					}
				}
			}
			continue
		}

		// Non-row visualization panel.
		if !isSupportedGrafanaPanelType(pType) {
			g.panelsSkipped++
			g.warn("unsupported_panel_type", path, panelID, pTitle,
				fmt.Sprintf("Skipped unsupported Grafana panel type %q", gp.Type))
			continue
		}

		if len(*out) >= domain.DashboardMaxPanels {
			g.panelsSkipped++
			g.warn("panel_limit_exceeded", path, panelID, pTitle,
				fmt.Sprintf("Panel limit (%d) reached; skipping panel %q", domain.DashboardMaxPanels, pTitle))
			continue
		}

		panel, ok := g.translateDataPanel(gp, panelID, pType, pTitle, path, yShift)
		if !ok {
			g.panelsSkipped++
			continue
		}
		*out = append(*out, panel)
		if bottom := panel.GridPos.Y + panel.GridPos.H; bottom > maxBottomY {
			maxBottomY = bottom
		}
	}

	return maxBottomY
}

func (g *grafanaImporter) countSkippedNonRows(panels []grafanaPanel, depth int) {
	for i := range panels {
		if strings.EqualFold(strings.TrimSpace(panels[i].Type), "row") {
			if depth < grafanaMaxPanelNestingDepth && len(panels[i].Panels) > 0 {
				g.countSkippedNonRows(panels[i].Panels, depth+1)
			}
		} else {
			g.panelsSkipped++
		}
	}
}

func (g *grafanaImporter) allocatePanelID(grafanaID, seq int, path, title string) string {
	base := fmt.Sprintf("panel-%d", seq)
	if grafanaID > 0 {
		base = fmt.Sprintf("panel-%d", grafanaID)
	}
	count := g.seenPanelIDs[base]
	g.seenPanelIDs[base] = count + 1
	if count == 0 {
		return base
	}
	unique := fmt.Sprintf("%s-%d", base, count+1)
	g.warn("duplicate_panel_id", path, unique, title,
		fmt.Sprintf("Disambiguated duplicate Grafana panel id %q to %q", base, unique))
	return unique
}

func isSupportedGrafanaPanelType(pType string) bool {
	switch domain.DashboardPanelType(pType) {
	case domain.DashboardPanelTypeTimeSeries,
		domain.DashboardPanelTypeStat,
		domain.DashboardPanelTypeGauge,
		domain.DashboardPanelTypeStateTimeline,
		domain.DashboardPanelTypeTable,
		domain.DashboardPanelTypeHeatmap,
		domain.DashboardPanelTypeBarChart,
		domain.DashboardPanelTypeBarGauge,
		domain.DashboardPanelTypeLogs:
		return true
	default:
		return false
	}
}

func (g *grafanaImporter) translateDataPanel(gp *grafanaPanel, panelID, pType, pTitle, path string, yShift int) (domain.DashboardPanel, bool) {
	panelDSType, panelDSUID := parseGrafanaDatasourceRef(gp.Datasource)
	if isGrafanaBuiltinDatasourceSentinel(panelDSUID) {
		panelDSUID = ""
	}
	resolvedDSUID := normalizeSimpleVarRef(panelDSUID)

	if len(gp.Links) > 0 {
		g.warn("unsupported_panel_links", path+".links", panelID, pTitle,
			fmt.Sprintf("Skipped %d Grafana panel link(s)", len(gp.Links)))
	}

	// Panel-level interval warning (e.g., "15s", "$smooth", unitless "5").
	if iv := strings.TrimSpace(gp.Interval); iv != "" {
		g.warnTargetInterval(iv, path+".interval", panelID, pTitle)
	}

	targets, firstTargetDSUID, distinctTargetDS := g.translateTargets(gp, panelID, pType, pTitle, path, panelDSType, panelDSUID)
	if len(targets) == 0 {
		g.warn("panel_skipped_no_targets", path+".targets", panelID, pTitle,
			"Skipped panel because it has no valid non-empty query targets")
		return domain.DashboardPanel{}, false
	}
	if resolvedDSUID == "" && firstTargetDSUID != "" {
		resolvedDSUID = normalizeSimpleVarRef(firstTargetDSUID)
	}
	if len(distinctTargetDS) > 1 {
		g.warn("mixed_target_datasources", path+".targets", panelID, pTitle,
			fmt.Sprintf("Panel targets reference multiple datasources (%s); using %q for the panel",
				strings.Join(distinctTargetDS, ", "), resolvedDSUID))
	}

	gridPos := g.clampGridPos(gp.GridPos, yShift, path+".gridPos", panelID, pTitle)
	options := g.translatePanelOptions(gp, panelID, pType, pTitle, path)
	overrides := g.translateOverrides(gp.FieldConfig.Overrides, panelID, pTitle, path+".fieldConfig.overrides")

	return domain.DashboardPanel{
		ID:            panelID,
		Type:          domain.DashboardPanelType(pType),
		Title:         pTitle,
		Description:   strings.TrimSpace(stripNUL(gp.Description)),
		GridPos:       gridPos,
		DatasourceUID: resolvedDSUID,
		Targets:       targets,
		Options:       options,
		Overrides:     overrides,
	}, true
}

func (g *grafanaImporter) clampGridPos(raw grafanaGridPos, yShift int, path, panelID, panelTitle string) domain.PanelGridPos {
	pos := domain.PanelGridPos{
		X: raw.X,
		Y: raw.Y + yShift,
		W: raw.W,
		H: raw.H,
	}
	clamped := false

	if pos.W <= 0 {
		pos.W = 12
		clamped = true
	}
	if pos.H <= 0 {
		pos.H = 8
		clamped = true
	}
	if pos.X < 0 {
		pos.X = 0
		clamped = true
	}
	if pos.X >= domain.DashboardGridColumns {
		pos.X = domain.DashboardGridColumns - 1
		clamped = true
	}
	if pos.Y < 0 {
		pos.Y = 0
		clamped = true
	}
	if pos.W > domain.DashboardGridColumns {
		pos.W = domain.DashboardGridColumns
		clamped = true
	}
	if pos.X+pos.W > domain.DashboardGridColumns {
		pos.W = domain.DashboardGridColumns - pos.X
		clamped = true
	}
	if pos.H > domain.DashboardMaxPanelHeight {
		pos.H = domain.DashboardMaxPanelHeight
		clamped = true
	}

	if clamped {
		g.warn("grid_pos_clamped", path, panelID, panelTitle,
			fmt.Sprintf("Clamped panel gridPos to x=%d y=%d w=%d h=%d", pos.X, pos.Y, pos.W, pos.H))
	}
	return pos
}

// --- Targets ---

func (g *grafanaImporter) translateTargets(gp *grafanaPanel, panelID, pType, pTitle, panelPath, panelDSType, panelDSUID string) ([]domain.PanelTarget, string, []string) {
	targets := make([]domain.PanelTarget, 0, len(gp.Targets))
	seenRefs := make(map[string]struct{}, len(gp.Targets))
	firstDSUID := ""
	seenTargetDS := make(map[string]struct{})
	var distinctTargetDS []string

	for i, gt := range gp.Targets {
		tPath := fmt.Sprintf("%s.targets[%d]", panelPath, i)
		if len(targets) >= domain.DashboardMaxTargetsPerPanel {
			g.warn("target_limit_exceeded", tPath, panelID, pTitle,
				fmt.Sprintf("Panel target limit (%d) reached; skipping remaining targets", domain.DashboardMaxTargetsPerPanel))
			break
		}

		// Normalize CRLF -> LF.
		expr := strings.ReplaceAll(strings.ReplaceAll(gt.Expr, "\r\n", "\n"), "\r", "\n")
		expr = strings.TrimSpace(stripNUL(expr))
		if expr == "" {
			g.warn("empty_target_expr", tPath, panelID, pTitle, "Skipped target with empty query expression")
			continue
		}

		tDSType, tDSUID := parseGrafanaDatasourceRef(gt.Datasource)
		if isGrafanaBuiltinDatasourceSentinel(tDSUID) {
			tDSUID = ""
		}
		if normalizedTargetDS := normalizeSimpleVarRef(tDSUID); normalizedTargetDS != "" {
			if firstDSUID == "" {
				firstDSUID = normalizedTargetDS
			}
			if _, seen := seenTargetDS[normalizedTargetDS]; !seen {
				seenTargetDS[normalizedTargetDS] = struct{}{}
				distinctTargetDS = append(distinctTargetDS, normalizedTargetDS)
			}
		}

		kind := g.resolveTargetKind(pType, tDSType, tDSUID, panelDSType, panelDSUID)

		refID := stripSingleLineControlChars(gt.RefID)
		if refID == "" {
			refID = defaultRefID(i)
		}
		if _, dup := seenRefs[refID]; dup {
			base := refID
			for n := 2; ; n++ {
				cand := fmt.Sprintf("%s%d", base, n)
				if _, exists := seenRefs[cand]; !exists {
					refID = cand
					break
				}
			}
		}
		seenRefs[refID] = struct{}{}

		format := strings.ToLower(strings.TrimSpace(gt.Format))
		switch format {
		case "", "time_series", "table", "heatmap", "logs":
		default:
			g.warn("unsupported_target_format", tPath+".format", panelID, pTitle,
				fmt.Sprintf("Unsupported target format %q; cleared to default", gt.Format))
			format = ""
		}
		if format == "" && pType == string(domain.DashboardPanelTypeLogs) {
			format = "logs"
		}

		legendFormat := gt.LegendFormat
		if strings.TrimSpace(legendFormat) == "__auto" {
			legendFormat = ""
			g.warn("legend_format_auto_stripped", tPath+".legendFormat", panelID, pTitle,
				"Stripped Grafana legendFormat \"__auto\" to empty default")
		}

		if iv := strings.TrimSpace(gt.Interval); iv != "" {
			g.warnTargetInterval(iv, tPath+".interval", panelID, pTitle)
		}
		if gt.Exemplar {
			g.warn("unsupported_target_feature", tPath+".exemplar", panelID, pTitle,
				"Target exemplar overlay is not supported and was ignored")
		}
		if kind == domain.PanelTargetKindLogs && hasLogQLConstructs(expr) {
			g.warn("logql_query_requires_review", tPath+".expr", panelID, pTitle,
				"Logs target contains LogQL pipeline/metric syntax that may require manual translation to VictoriaLogs LogsQL")
		}

		targets = append(targets, domain.PanelTarget{
			RefID:        refID,
			Kind:         kind,
			Expr:         expr,
			Instant:      gt.Instant || strings.EqualFold(strings.TrimSpace(gt.QueryType), "instant"),
			Format:       format,
			LegendFormat: legendFormat,
			Hide:         gt.Hide,
		})
	}

	return targets, firstDSUID, distinctTargetDS
}

func (g *grafanaImporter) resolveTargetKind(pType, tDSType, tDSUID, panelDSType, panelDSUID string) domain.PanelTargetKind {
	if pType == string(domain.DashboardPanelTypeLogs) {
		return domain.PanelTargetKindLogs
	}
	if kind, ok := mapGrafanaDatasourcePlugin(tDSType); ok {
		if kind == domain.DatasourceKindLogs {
			return domain.PanelTargetKindLogs
		}
		return domain.PanelTargetKindMetrics
	}
	if kind := g.lookupDSVarKind(tDSUID); kind != "" {
		if kind == domain.DatasourceKindLogs {
			return domain.PanelTargetKindLogs
		}
		return domain.PanelTargetKindMetrics
	}
	if kind, ok := mapGrafanaDatasourcePlugin(panelDSType); ok {
		if kind == domain.DatasourceKindLogs {
			return domain.PanelTargetKindLogs
		}
		return domain.PanelTargetKindMetrics
	}
	if kind := g.lookupDSVarKind(panelDSUID); kind != "" {
		if kind == domain.DatasourceKindLogs {
			return domain.PanelTargetKindLogs
		}
		return domain.PanelTargetKindMetrics
	}
	return domain.PanelTargetKindMetrics
}

func (g *grafanaImporter) warnTargetInterval(iv, path, panelID, panelTitle string) {
	if grafanaUnitlessIntervalRe.MatchString(iv) {
		g.warn("unsupported_target_interval", path, panelID, panelTitle,
			fmt.Sprintf("Ignored unitless Grafana interval %q; Theia computes query step automatically", iv))
		return
	}
	g.warn("unsupported_target_interval", path, panelID, panelTitle,
		fmt.Sprintf("Ignored Grafana interval %q; Theia computes query step automatically", iv))
}

func hasLogQLConstructs(expr string) bool {
	needles := []string{
		"count_over_time(",
		"rate(",
		"| regexp",
		"|~",
		"!~",
		":raw}",
		"$__range",
		"__never_match_mikrotik_logs__",
		"$exclude",
	}
	for _, needle := range needles {
		if strings.Contains(expr, needle) {
			return true
		}
	}
	return false
}

func defaultRefID(idx int) string {
	if idx < 26 {
		return string(rune('A' + idx))
	}
	return fmt.Sprintf("T%d", idx+1)
}

// --- FieldConfig Defaults, Options, Thresholds, Mappings, Overrides, Transformations ---

func (g *grafanaImporter) translatePanelOptions(gp *grafanaPanel, panelID, pType, pTitle, panelPath string) domain.PanelOptions {
	var opts domain.PanelOptions
	def := gp.FieldConfig.Defaults

	opts.Unit = strings.TrimSpace(def.Unit)
	if def.Decimals != nil {
		d := *def.Decimals
		if d < 0 {
			d = 0
			g.warn("field_clamped", panelPath+".fieldConfig.defaults.decimals", panelID, pTitle, "Clamped negative decimals to 0")
		} else if d > 6 {
			d = 6
			g.warn("field_clamped", panelPath+".fieldConfig.defaults.decimals", panelID, pTitle, "Clamped decimals > 6 to 6")
		}
		opts.Decimals = &d
	}

	opts.Min, opts.Max = g.sanitizeBounds(def.Min, def.Max, panelPath+".fieldConfig.defaults", panelID, pTitle)

	if strings.TrimSpace(def.NoValue) != "" {
		g.warn("unsupported_field_config", panelPath+".fieldConfig.defaults.noValue", panelID, pTitle,
			fmt.Sprintf("Ignored unsupported Grafana noValue display override %q", def.NoValue))
	}
	if def.Color != nil {
		mode := strings.ToLower(strings.TrimSpace(def.Color.Mode))
		if mode != "" && mode != "palette-classic" && mode != "thresholds" {
			g.warn("unsupported_field_config", panelPath+".fieldConfig.defaults.color.mode", panelID, pTitle,
				fmt.Sprintf("Ignored unsupported Grafana color mode %q", def.Color.Mode))
		}
	}

	var thresholdStyle string
	if def.Custom != nil {
		c := def.Custom
		switch strings.ToLower(strings.TrimSpace(c.DrawStyle)) {
		case "line", "bars", "points":
			opts.DrawStyle = strings.ToLower(strings.TrimSpace(c.DrawStyle))
		}
		if c.BarAlignment >= -1 && c.BarAlignment <= 1 {
			opts.BarAlignment = c.BarAlignment
		}
		if c.Stacking != nil {
			switch strings.ToLower(strings.TrimSpace(c.Stacking.Mode)) {
			case "none", "normal", "percent":
				opts.Stacking = strings.ToLower(strings.TrimSpace(c.Stacking.Mode))
			}
		}
		if c.FillOpacity != nil {
			v := *c.FillOpacity
			if v < 0 {
				v = 0
			} else if v > 100 {
				v = 100
			}
			opts.FillOpacity = &v
		}
		if c.LineWidth != nil {
			v := *c.LineWidth
			if v < 0 {
				v = 0
			} else if v > 10 {
				v = 10
			}
			opts.LineWidth = &v
		}
		opts.SpanNulls = g.parseSpanNulls(c.SpanNulls, panelPath+".fieldConfig.defaults.custom.spanNulls", panelID, pTitle)

		axisPlacement := strings.ToLower(strings.TrimSpace(c.AxisPlacement))
		axisLabel := strings.TrimSpace(c.AxisLabel)
		if axisPlacement == "right" {
			opts.RightYAxis = &domain.PanelAxisOptions{Label: axisLabel}
		} else if axisPlacement == "left" || axisLabel != "" {
			opts.LeftYAxis = &domain.PanelAxisOptions{Label: axisLabel}
		}

		if c.ThresholdsStyle != nil {
			thresholdStyle = g.translateThresholdStyle(c.ThresholdsStyle.Mode, panelPath+".fieldConfig.defaults.custom.thresholdsStyle", panelID, pTitle)
		}

		if interp := strings.ToLower(strings.TrimSpace(c.LineInterpolation)); interp != "" && interp != "linear" {
			g.warn("unsupported_field_config", panelPath+".fieldConfig.defaults.custom.lineInterpolation", panelID, pTitle,
				fmt.Sprintf("Ignored unsupported lineInterpolation %q", c.LineInterpolation))
		}
		if strings.EqualFold(strings.TrimSpace(c.ShowPoints), "always") {
			g.warn("unsupported_field_config", panelPath+".fieldConfig.defaults.custom.showPoints", panelID, pTitle,
				"Ignored unsupported showPoints \"always\"")
		}
		if grad := strings.ToLower(strings.TrimSpace(c.GradientMode)); grad != "" && grad != "none" {
			g.warn("unsupported_field_config", panelPath+".fieldConfig.defaults.custom.gradientMode", panelID, pTitle,
				fmt.Sprintf("Ignored unsupported gradientMode %q", c.GradientMode))
		}
	}

	if def.Thresholds != nil {
		opts.Thresholds = g.translateThresholds(def.Thresholds, thresholdStyle, panelPath+".fieldConfig.defaults.thresholds", panelID, pTitle)
	}
	if len(def.Mappings) > 0 {
		opts.ValueMappings = g.translateValueMappings(def.Mappings, panelPath+".fieldConfig.defaults.mappings", panelID, pTitle)
	}

	// Panel options.
	goOpts := gp.Options
	if goOpts.Legend != nil {
		show := true
		if goOpts.Legend.ShowLegend != nil {
			show = *goOpts.Legend.ShowLegend
		} else if goOpts.Legend.Show != nil {
			show = *goOpts.Legend.Show
		}
		leg := &domain.PanelLegendOptions{Show: show}
		switch strings.ToLower(strings.TrimSpace(goOpts.Legend.Placement)) {
		case "bottom", "right":
			leg.Placement = strings.ToLower(strings.TrimSpace(goOpts.Legend.Placement))
		}
		switch strings.ToLower(strings.TrimSpace(goOpts.Legend.DisplayMode)) {
		case "list", "table":
			leg.DisplayMode = strings.ToLower(strings.TrimSpace(goOpts.Legend.DisplayMode))
		}
		if len(goOpts.Legend.Calcs) > 0 {
			leg.Calcs = append([]string(nil), goOpts.Legend.Calcs...)
		}
		opts.Legend = leg
	}

	if goOpts.Tooltip != nil {
		tt := &domain.PanelTooltipOptions{}
		switch strings.ToLower(strings.TrimSpace(goOpts.Tooltip.Mode)) {
		case "single", "multi", "none":
			tt.Mode = strings.ToLower(strings.TrimSpace(goOpts.Tooltip.Mode))
		}
		switch strings.ToLower(strings.TrimSpace(goOpts.Tooltip.Sort)) {
		case "none", "asc", "desc":
			tt.Sort = strings.ToLower(strings.TrimSpace(goOpts.Tooltip.Sort))
		}
		if tt.Mode != "" || tt.Sort != "" {
			opts.Tooltip = tt
		}
	}

	switch strings.ToLower(strings.TrimSpace(goOpts.TextMode)) {
	case "auto", "value", "name", "value_and_name":
		opts.TextMode = strings.ToLower(strings.TrimSpace(goOpts.TextMode))
	}
	switch strings.ToLower(strings.TrimSpace(goOpts.GraphMode)) {
	case "none", "area":
		opts.GraphMode = strings.ToLower(strings.TrimSpace(goOpts.GraphMode))
	}
	switch strings.ToLower(strings.TrimSpace(goOpts.Orientation)) {
	case "auto", "horizontal", "vertical":
		opts.BarOrientation = strings.ToLower(strings.TrimSpace(goOpts.Orientation))
	}
	switch strings.ToLower(strings.TrimSpace(goOpts.DisplayMode)) {
	case "basic", "gradient", "lcd":
		opts.BarDisplayMode = strings.ToLower(strings.TrimSpace(goOpts.DisplayMode))
	}
	if goOpts.ShowUnfilled != nil {
		v := *goOpts.ShowUnfilled
		opts.ShowUnfilled = &v
	}
	if goOpts.MergeValues != nil {
		v := *goOpts.MergeValues
		opts.MergeValues = &v
	}
	if goOpts.RowHeight != nil {
		rh := *goOpts.RowHeight
		if !isFinite(rh) {
			rh = 0.8
			g.warn("field_clamped", panelPath+".options.rowHeight", panelID, pTitle, "Replaced non-finite rowHeight with 0.8")
		} else if rh < 0.1 {
			rh = 0.1
			g.warn("field_clamped", panelPath+".options.rowHeight", panelID, pTitle, "Clamped rowHeight < 0.1 to 0.1")
		} else if rh > 1.0 {
			rh = 1.0
			g.warn("field_clamped", panelPath+".options.rowHeight", panelID, pTitle, "Clamped rowHeight > 1.0 to 1.0")
		}
		opts.RowHeight = &rh
	}

	if goOpts.ReduceOptions != nil && len(goOpts.ReduceOptions.Calcs) > 0 {
		opts.ReduceCalc = g.translateReduceCalc(goOpts.ReduceOptions.Calcs[0], panelPath+".options.reduceOptions.calcs[0]", panelID, pTitle)
	}

	// BarChart-specific options.
	if pType == string(domain.DashboardPanelTypeBarChart) {
		switch strings.ToLower(strings.TrimSpace(goOpts.Stacking)) {
		case "none", "normal", "percent":
			opts.Stacking = strings.ToLower(strings.TrimSpace(goOpts.Stacking))
		}
		if goOpts.BarWidth != nil {
			g.warn("unsupported_panel_option", panelPath+".options.barWidth", panelID, pTitle, "Ignored unsupported barchart option barWidth")
		}
		if goOpts.GroupWidth != nil {
			g.warn("unsupported_panel_option", panelPath+".options.groupWidth", panelID, pTitle, "Ignored unsupported barchart option groupWidth")
		}
		if goOpts.BarRadius != nil {
			g.warn("unsupported_panel_option", panelPath+".options.barRadius", panelID, pTitle, "Ignored unsupported barchart option barRadius")
		}
	}

	// Heatmap-specific options.
	if pType == string(domain.DashboardPanelTypeHeatmap) {
		hs := &domain.PanelHeatmapScale{}
		hasHeatmapOpt := false
		if goOpts.Color != nil {
			switch strings.ToLower(strings.TrimSpace(goOpts.Color.Scale)) {
			case "linear", "exponential", "log":
				hs.Scale = strings.ToLower(strings.TrimSpace(goOpts.Color.Scale))
				hasHeatmapOpt = true
			}
			if goOpts.Color.Exponent != nil && isFinite(*goOpts.Color.Exponent) {
				v := *goOpts.Color.Exponent
				hs.Exponent = &v
				hasHeatmapOpt = true
			}
			if goOpts.Color.Steps != nil && *goOpts.Color.Steps >= 1 {
				v := *goOpts.Color.Steps
				hs.Steps = &v
				hasHeatmapOpt = true
			}
			if scheme := strings.TrimSpace(goOpts.Color.Scheme); scheme != "" {
				hs.ColorScheme = scheme
				hasHeatmapOpt = true
			}
		}
		if goOpts.CellGap != nil && *goOpts.CellGap >= 0 {
			v := *goOpts.CellGap
			hs.CellGap = &v
			hasHeatmapOpt = true
		}
		if goOpts.FilterValues != nil && goOpts.FilterValues.LE != nil && isFinite(*goOpts.FilterValues.LE) {
			v := *goOpts.FilterValues.LE
			hs.FilterLE = &v
			hasHeatmapOpt = true
		}
		if hasHeatmapOpt {
			opts.HeatmapScale = hs
		}
		if len(bytes.TrimSpace(goOpts.Exemplars)) > 0 && !bytes.Equal(bytes.TrimSpace(goOpts.Exemplars), []byte("null")) {
			g.warn("unsupported_panel_option", panelPath+".options.exemplars", panelID, pTitle, "Ignored unsupported heatmap option exemplars")
		}
	}

	// Logs-specific options.
	if pType == string(domain.DashboardPanelTypeLogs) {
		lo := &domain.PanelLogsOptions{}
		hasLogsOpt := false
		if goOpts.ShowTime != nil {
			v := *goOpts.ShowTime
			lo.ShowTime = &v
			hasLogsOpt = true
		}
		if goOpts.ShowLabels != nil {
			v := *goOpts.ShowLabels
			lo.ShowLabels = &v
			hasLogsOpt = true
		}
		if goOpts.WrapLogMessage != nil {
			v := *goOpts.WrapLogMessage
			lo.WrapLogMessage = &v
			hasLogsOpt = true
		}
		if goOpts.EnableLogDetails != nil {
			v := *goOpts.EnableLogDetails
			lo.EnableDetails = &v
			hasLogsOpt = true
		}
		switch strings.ToLower(strings.TrimSpace(goOpts.SortOrder)) {
		case "descending", "desc":
			lo.SortOrder = "desc"
			hasLogsOpt = true
		case "ascending", "asc":
			lo.SortOrder = "asc"
			hasLogsOpt = true
		}
		if hasLogsOpt {
			opts.LogsOptions = lo
		}

		var unsupportedLogOpts []string
		if d := strings.ToLower(strings.TrimSpace(goOpts.DedupStrategy)); d != "" && d != "none" {
			unsupportedLogOpts = append(unsupportedLogOpts, "dedupStrategy")
		}
		if goOpts.EnableInfiniteScrolling != nil && *goOpts.EnableInfiniteScrolling {
			unsupportedLogOpts = append(unsupportedLogOpts, "enableInfiniteScrolling")
		}
		if goOpts.PrettifyLogMessage != nil && *goOpts.PrettifyLogMessage {
			unsupportedLogOpts = append(unsupportedLogOpts, "prettifyLogMessage")
		}
		if goOpts.ShowCommonLabels != nil && *goOpts.ShowCommonLabels {
			unsupportedLogOpts = append(unsupportedLogOpts, "showCommonLabels")
		}
		if goOpts.ShowControls != nil && *goOpts.ShowControls {
			unsupportedLogOpts = append(unsupportedLogOpts, "showControls")
		}
		if goOpts.UnwrappedColumns != nil && *goOpts.UnwrappedColumns {
			unsupportedLogOpts = append(unsupportedLogOpts, "unwrappedColumns")
		}
		if len(unsupportedLogOpts) > 0 {
			g.warn("unsupported_panel_option", panelPath+".options", panelID, pTitle,
				fmt.Sprintf("Ignored unsupported Grafana logs option(s): %s", strings.Join(unsupportedLogOpts, ", ")))
		}
	}

	// Transformations.
	if len(gp.Transformations) > 0 {
		opts.Transformations = g.translateTransformations(gp.Transformations, panelPath+".transformations", panelID, pTitle)
	}

	return opts
}

func (g *grafanaImporter) sanitizeBounds(minVal, maxVal *float64, path, panelID, panelTitle string) (*float64, *float64) {
	var outMin, outMax *float64
	if minVal != nil {
		if isFinite(*minVal) {
			v := *minVal
			outMin = &v
		} else {
			g.warn("field_clamped", path+".min", panelID, panelTitle, "Dropped non-finite min bound")
		}
	}
	if maxVal != nil {
		if isFinite(*maxVal) {
			v := *maxVal
			outMax = &v
		} else {
			g.warn("field_clamped", path+".max", panelID, panelTitle, "Dropped non-finite max bound")
		}
	}
	if outMin != nil && outMax != nil && *outMin > *outMax {
		g.warn("field_clamped", path, panelID, panelTitle,
			fmt.Sprintf("Dropped invalid bounds where min (%v) > max (%v)", *outMin, *outMax))
		return nil, nil
	}
	return outMin, outMax
}

func (g *grafanaImporter) parseSpanNulls(raw json.RawMessage, path, panelID, panelTitle string) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err == nil {
		return b
	}
	var num float64
	if err := json.Unmarshal(trimmed, &num); err == nil {
		g.warn("unsupported_field_config", path, panelID, panelTitle,
			fmt.Sprintf("Numeric spanNulls threshold (%v ms) approximated as boolean true", num))
		return num > 0
	}
	return false
}

func (g *grafanaImporter) translateThresholdStyle(mode, path, panelID, panelTitle string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "off", "line", "area":
		return strings.ToLower(strings.TrimSpace(mode))
	case "dashed":
		g.warn("unsupported_field_config", path, panelID, panelTitle,
			"Mapped Grafana thresholdsStyle \"dashed\" to \"line\"")
		return "line"
	case "dashed+area":
		g.warn("unsupported_field_config", path, panelID, panelTitle,
			"Mapped Grafana thresholdsStyle \"dashed+area\" to \"area\"")
		return "area"
	default:
		g.warn("unsupported_field_config", path, panelID, panelTitle,
			fmt.Sprintf("Unsupported Grafana thresholdsStyle %q; defaulting to \"off\"", mode))
		return "off"
	}
}

func (g *grafanaImporter) translateThresholds(gt *grafanaThresholds, style, path, panelID, panelTitle string) *domain.PanelThresholds {
	if gt == nil {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(gt.Mode))
	if mode != "" && mode != "absolute" && mode != "percentage" {
		g.warn("unsupported_field_config", path+".mode", panelID, panelTitle,
			fmt.Sprintf("Unsupported threshold mode %q; defaulting to absolute", gt.Mode))
		mode = "absolute"
	}

	steps := make([]domain.PanelThresholdStep, 0, len(gt.Steps))
	for i, s := range gt.Steps {
		if len(steps) >= domain.DashboardMaxThresholds {
			g.warn("threshold_limit_exceeded", fmt.Sprintf("%s.steps[%d]", path, i), panelID, panelTitle,
				fmt.Sprintf("Threshold step limit (%d) reached; skipping remaining steps", domain.DashboardMaxThresholds))
			break
		}
		color := strings.TrimSpace(s.Color)
		if color == "" {
			color = "green"
		}
		var val *float64
		if s.Value != nil {
			if !isFinite(*s.Value) {
				g.warn("field_clamped", fmt.Sprintf("%s.steps[%d].value", path, i), panelID, panelTitle,
					"Skipped threshold step with non-finite value")
				continue
			}
			v := *s.Value
			val = &v
		}
		steps = append(steps, domain.PanelThresholdStep{Value: val, Color: color})
	}

	if len(steps) == 0 && mode == "" && style == "" {
		return nil
	}
	return &domain.PanelThresholds{
		Mode:  mode,
		Style: style,
		Steps: steps,
	}
}

func (g *grafanaImporter) translateReduceCalc(calc, path, panelID, panelTitle string) string {
	switch strings.TrimSpace(calc) {
	case "lastNotNull", "mean", "max", "min", "sum", "firstNotNull":
		return strings.TrimSpace(calc)
	case "last":
		g.warn("reduce_calc_normalized", path, panelID, panelTitle,
			"Normalized Grafana reduceOptions calc \"last\" to \"lastNotNull\"")
		return "lastNotNull"
	case "first":
		g.warn("reduce_calc_normalized", path, panelID, panelTitle,
			"Normalized Grafana reduceOptions calc \"first\" to \"firstNotNull\"")
		return "firstNotNull"
	default:
		g.warn("unsupported_reduce_calc", path, panelID, panelTitle,
			fmt.Sprintf("Unsupported reduceOptions calc %q; defaulting to \"lastNotNull\"", calc))
		return "lastNotNull"
	}
}

func (g *grafanaImporter) translateValueMappings(mappings []grafanaValueMapping, path, panelID, panelTitle string) []domain.PanelValueMapping {
	out := make([]domain.PanelValueMapping, 0, len(mappings))
	appendMapping := func(m domain.PanelValueMapping, mPath string) bool {
		if len(out) >= domain.DashboardMaxValueMappings {
			g.warn("value_mapping_limit_exceeded", mPath, panelID, panelTitle,
				fmt.Sprintf("Value mapping limit (%d) reached; skipping remaining mappings", domain.DashboardMaxValueMappings))
			return false
		}
		out = append(out, m)
		return true
	}

	for i, gm := range mappings {
		mPath := fmt.Sprintf("%s[%d]", path, i)
		mType := strings.ToLower(strings.TrimSpace(gm.Type))
		switch mType {
		case "value":
			var entries map[string]struct {
				Text  string `json:"text"`
				Color string `json:"color"`
				Index int    `json:"index"`
			}
			if err := json.Unmarshal(gm.Options, &entries); err != nil {
				continue
			}
			type kv struct {
				key   string
				text  string
				color string
				index int
			}
			sorted := make([]kv, 0, len(entries))
			for k, v := range entries {
				sorted = append(sorted, kv{key: k, text: v.Text, color: v.Color, index: v.Index})
			}
			sort.Slice(sorted, func(a, b int) bool {
				if sorted[a].index != sorted[b].index {
					return sorted[a].index < sorted[b].index
				}
				return sorted[a].key < sorted[b].key
			})
			for _, item := range sorted {
				if cmp := grafanaComparisonMapRe.FindStringSubmatch(item.key); len(cmp) == 3 {
					op := cmp[1]
					num, err := strconv.ParseFloat(cmp[2], 64)
					if err == nil && isFinite(num) {
						rm := domain.PanelValueMapping{
							Type:  "range",
							Text:  item.text,
							Color: item.color,
						}
						switch op {
						case ">":
							v := num + grafanaComparisonEpsilon
							rm.From = &v
						case ">=":
							v := num
							rm.From = &v
						case "<":
							v := num - grafanaComparisonEpsilon
							rm.To = &v
						case "<=":
							v := num
							rm.To = &v
						}
						g.warn("value_mapping_comparison_normalized", mPath, panelID, panelTitle,
							fmt.Sprintf("Normalized comparison value mapping %q into a range mapping", item.key))
						if !appendMapping(rm, mPath) {
							return out
						}
						continue
					}
				}
				if !appendMapping(domain.PanelValueMapping{
					Type:  "value",
					Match: item.key,
					Text:  item.text,
					Color: item.color,
				}, mPath) {
					return out
				}
			}

		case "range":
			var opt struct {
				From   *float64 `json:"from"`
				To     *float64 `json:"to"`
				Result struct {
					Text  string `json:"text"`
					Color string `json:"color"`
				} `json:"result"`
			}
			if err := json.Unmarshal(gm.Options, &opt); err != nil {
				continue
			}
			if (opt.From != nil && !isFinite(*opt.From)) || (opt.To != nil && !isFinite(*opt.To)) ||
				(opt.From != nil && opt.To != nil && *opt.From > *opt.To) {
				g.warn("invalid_value_mapping", mPath, panelID, panelTitle, "Skipped range value mapping with invalid bounds")
				continue
			}
			if !appendMapping(domain.PanelValueMapping{
				Type:  "range",
				From:  opt.From,
				To:    opt.To,
				Text:  opt.Result.Text,
				Color: opt.Result.Color,
			}, mPath) {
				return out
			}

		case "regex":
			var opt struct {
				Pattern string `json:"pattern"`
				Result  struct {
					Text  string `json:"text"`
					Color string `json:"color"`
				} `json:"result"`
			}
			if err := json.Unmarshal(gm.Options, &opt); err != nil {
				continue
			}
			if !appendMapping(domain.PanelValueMapping{
				Type:  "regex",
				Match: opt.Pattern,
				Text:  opt.Result.Text,
				Color: opt.Result.Color,
			}, mPath) {
				return out
			}

		case "special":
			var opt struct {
				Match  string `json:"match"`
				Result struct {
					Text  string `json:"text"`
					Color string `json:"color"`
				} `json:"result"`
			}
			if err := json.Unmarshal(gm.Options, &opt); err != nil {
				continue
			}
			if !appendMapping(domain.PanelValueMapping{
				Type:  "special",
				Match: opt.Match,
				Text:  opt.Result.Text,
				Color: opt.Result.Color,
			}, mPath) {
				return out
			}

		default:
			g.warn("unsupported_value_mapping", mPath, panelID, panelTitle,
				fmt.Sprintf("Skipped unsupported value mapping type %q", gm.Type))
		}
	}

	return out
}

func (g *grafanaImporter) translateOverrides(rawOverrides []grafanaOverride, panelID, panelTitle, path string) []domain.PanelFieldOverride {
	if len(rawOverrides) == 0 {
		return nil
	}

	type matcherKey struct {
		id    string
		value string
	}
	out := make([]domain.PanelFieldOverride, 0, len(rawOverrides))
	indexByKey := make(map[matcherKey]int, len(rawOverrides))

	for i, ov := range rawOverrides {
		ovPath := fmt.Sprintf("%s[%d]", path, i)
		mID := strings.TrimSpace(ov.Matcher.ID)
		switch mID {
		case "byFrameRefID", "byName", "byRegexp":
		default:
			g.warn("unsupported_override_matcher", ovPath+".matcher", panelID, panelTitle,
				fmt.Sprintf("Skipped unsupported override matcher %q", ov.Matcher.ID))
			continue
		}

		var mVal string
		if err := json.Unmarshal(ov.Matcher.Options, &mVal); err != nil || strings.TrimSpace(mVal) == "" {
			g.warn("unsupported_override_matcher", ovPath+".matcher.options", panelID, panelTitle,
				fmt.Sprintf("Skipped override matcher %q with non-string or empty options", mID))
			continue
		}
		mVal = strings.TrimSpace(mVal)

		parsed := domain.PanelFieldOverride{
			Matcher: domain.PanelOverrideMatcher{ID: mID, Value: mVal},
		}
		supportedProps := 0
		for j, prop := range ov.Properties {
			pPath := fmt.Sprintf("%s.properties[%d]", ovPath, j)
			switch prop.ID {
			case "custom.axisPlacement":
				var side string
				if err := json.Unmarshal(prop.Value, &side); err == nil {
					side = strings.ToLower(strings.TrimSpace(side))
					if side == "left" || side == "right" {
						parsed.AxisSide = side
						supportedProps++
						continue
					}
				}
				g.warn("unsupported_override_property", pPath, panelID, panelTitle,
					fmt.Sprintf("Ignored unsupported axisPlacement override value for matcher %s=%q", mID, mVal))

			case "unit":
				var unit string
				if err := json.Unmarshal(prop.Value, &unit); err == nil && strings.TrimSpace(unit) != "" {
					parsed.Unit = strings.TrimSpace(unit)
					supportedProps++
				}

			case "color":
				if color := parseGrafanaOverrideColor(prop.Value); color != "" {
					parsed.Color = color
					supportedProps++
				} else {
					g.warn("unsupported_override_property", pPath, panelID, panelTitle,
						fmt.Sprintf("Ignored unsupported color override value for matcher %s=%q", mID, mVal))
				}

			case "displayName":
				var title string
				if err := json.Unmarshal(prop.Value, &title); err == nil && strings.TrimSpace(title) != "" {
					parsed.Title = strings.TrimSpace(title)
					supportedProps++
				}

			case "decimals":
				var dec int
				if err := json.Unmarshal(prop.Value, &dec); err == nil {
					if dec < 0 {
						dec = 0
					} else if dec > 6 {
						dec = 6
					}
					parsed.Decimals = &dec
					supportedProps++
				}

			case "thresholds":
				var gt grafanaThresholds
				if err := json.Unmarshal(prop.Value, &gt); err == nil {
					if th := g.translateThresholds(&gt, "", pPath, panelID, panelTitle); th != nil {
						parsed.Thresholds = th
						supportedProps++
					}
				}

			default:
				g.warn("unsupported_override_property", pPath, panelID, panelTitle,
					fmt.Sprintf("Ignored unsupported override property %q on matcher %s=%q", prop.ID, mID, mVal))
			}
		}

		if supportedProps == 0 {
			continue
		}

		key := matcherKey{id: mID, value: mVal}
		if existingIdx, dup := indexByKey[key]; dup {
			mergePanelFieldOverride(&out[existingIdx], parsed)
			g.warn("duplicate_override_merged", ovPath, panelID, panelTitle,
				fmt.Sprintf("Merged duplicate override for %s=%q", mID, mVal))
			continue
		}

		if len(out) >= domain.DashboardMaxOverrides {
			g.warn("override_limit_exceeded", ovPath, panelID, panelTitle,
				fmt.Sprintf("Override limit (%d) reached; skipping remaining overrides", domain.DashboardMaxOverrides))
			break
		}
		indexByKey[key] = len(out)
		out = append(out, parsed)
	}

	if len(out) == 0 {
		return nil
	}
	return out
}

func parseGrafanaOverrideColor(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	if trimmed[0] == '{' {
		var obj struct {
			FixedColor string `json:"fixedColor"`
		}
		if err := json.Unmarshal(trimmed, &obj); err == nil {
			return strings.TrimSpace(obj.FixedColor)
		}
	}
	return ""
}

func mergePanelFieldOverride(dst *domain.PanelFieldOverride, src domain.PanelFieldOverride) {
	if src.AxisSide != "" {
		dst.AxisSide = src.AxisSide
	}
	if src.Unit != "" {
		dst.Unit = src.Unit
	}
	if src.Color != "" {
		dst.Color = src.Color
	}
	if src.Title != "" {
		dst.Title = src.Title
	}
	if src.Decimals != nil {
		d := *src.Decimals
		dst.Decimals = &d
	}
	if src.Thresholds != nil {
		dst.Thresholds = src.Thresholds
	}
}

func (g *grafanaImporter) translateTransformations(raw []grafanaTransformation, path, panelID, panelTitle string) []domain.PanelTransformation {
	out := make([]domain.PanelTransformation, 0, len(raw))
	for i, tr := range raw {
		tPath := fmt.Sprintf("%s[%d]", path, i)
		id := strings.TrimSpace(tr.ID)
		switch id {
		case "seriesToRows", "organize", "sortBy", "renameByRegex", "limit":
		default:
			g.warn("unsupported_transformation", tPath, panelID, panelTitle,
				fmt.Sprintf("Skipped unsupported Grafana transformation %q", tr.ID))
			continue
		}
		if len(out) >= domain.DashboardMaxTransformations {
			g.warn("transformation_limit_exceeded", tPath, panelID, panelTitle,
				fmt.Sprintf("Transformation limit (%d) reached; skipping remaining transformations", domain.DashboardMaxTransformations))
			break
		}
		var optCopy map[string]any
		if tr.Options != nil {
			optCopy = make(map[string]any, len(tr.Options))
			for k, v := range tr.Options {
				optCopy[k] = v
			}
		}
		out = append(out, domain.PanelTransformation{
			ID:      id,
			Options: optCopy,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
