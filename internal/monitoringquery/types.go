package monitoringquery

// This file defines sentinel errors, bounds, and canonical request/response DTOs
// for the Milestone 3 unified monitoring query proxy.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

const (
	// MaxResponseBytes caps all upstream HTTP response reads to prevent OOM.
	MaxResponseBytes int64 = 16 << 20 // 16 MiB

	// DefaultSeriesLimit and MaxSeriesLimit bound /api/v1/series cardinality.
	DefaultSeriesLimit = 500
	MaxSeriesLimit     = 2000

	// DefaultRawLogsLimit and MaxRawLogsLimit bound raw log query page sizes.
	DefaultRawLogsLimit = 200
	MaxRawLogsLimit     = 2000

	// DefaultTimeoutSeconds and MaxTimeoutSeconds bound per-query timeouts.
	DefaultTimeoutSeconds = 15
	MaxTimeoutSeconds     = 60
)

// Sentinel errors returned by the query proxy and adapters.
var (
	ErrDatasourceNotConfigured = errors.New("monitoring datasource is not configured")
	ErrBadQuery                = errors.New("invalid monitoring query")
	ErrPermissionDenied        = errors.New("permission denied")
	ErrResponseTooLarge        = errors.New("upstream response exceeded maximum size")
	ErrUpstreamRedirectBlocked = errors.New("upstream redirect blocked")
	ErrUpstreamTimeout         = errors.New("upstream request timed out")
	ErrUpstreamFailed          = errors.New("upstream request failed")
)

// ConnectionTestStatus classifies the outcome of a datasource connectivity test.
type ConnectionTestStatus string

const (
	ConnectionTestOK          ConnectionTestStatus = "ok"
	ConnectionTestAuthFailed  ConnectionTestStatus = "auth_failed"
	ConnectionTestBlocked     ConnectionTestStatus = "blocked"
	ConnectionTestTimeout     ConnectionTestStatus = "timeout"
	ConnectionTestUnreachable ConnectionTestStatus = "unreachable"
	ConnectionTestError       ConnectionTestStatus = "error"
)

// ConnectionTestResult reports the outcome of testing a saved or draft datasource.
type ConnectionTestResult struct {
	OK        bool                 `json:"ok"`
	Status    ConnectionTestStatus `json:"status"`
	LatencyMS int64                `json:"latency_ms"`
	Version   string               `json:"version,omitempty"`
	Message   string               `json:"message"`
}

// SamplePoint represents a single metric sample marshaled as [timestampMs, number | null].
// NaN and +/-Inf values are converted to JSON null so encoding/json never fails
// and chart renderers display clean gaps natively.
type SamplePoint struct {
	TimestampMS int64
	Value       *float64
}

// NewSamplePoint builds a SamplePoint, turning NaN and +/-Inf into a nil (JSON null) value.
func NewSamplePoint(timestampMS int64, value float64) SamplePoint {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return SamplePoint{TimestampMS: timestampMS, Value: nil}
	}
	v := value
	return SamplePoint{TimestampMS: timestampMS, Value: &v}
}

// MarshalJSON encodes SamplePoint as a 2-element JSON array [timestampMs, number|null].
func (p SamplePoint) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.Grow(32)
	buf.WriteByte('[')
	buf.WriteString(strconv.FormatInt(p.TimestampMS, 10))
	buf.WriteByte(',')
	if p.Value == nil || math.IsNaN(*p.Value) || math.IsInf(*p.Value, 0) {
		buf.WriteString("null")
	} else {
		buf.WriteString(strconv.FormatFloat(*p.Value, 'g', -1, 64))
	}
	buf.WriteByte(']')
	return buf.Bytes(), nil
}

// UnmarshalJSON decodes a 2-element JSON array [timestampMs, number|null] into SamplePoint.
func (p *SamplePoint) UnmarshalJSON(data []byte) error {
	var raw [2]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("decode sample point tuple: %w", err)
	}
	var ts float64
	if err := json.Unmarshal(raw[0], &ts); err != nil {
		return fmt.Errorf("decode sample point timestamp: %w", err)
	}
	p.TimestampMS = int64(math.Round(ts))

	trimmed := bytes.TrimSpace(raw[1])
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		p.Value = nil
		return nil
	}
	var val float64
	if err := json.Unmarshal(trimmed, &val); err != nil {
		return fmt.Errorf("decode sample point value: %w", err)
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		p.Value = nil
		return nil
	}
	p.Value = &val
	return nil
}

// InstantSeries is one time series returned by an instant PromQL/MetricsQL query.
type InstantSeries struct {
	Metric map[string]string `json:"metric"`
	Value  SamplePoint       `json:"value"`
}

// RangeSeries is one time series returned by a range PromQL/MetricsQL query.
type RangeSeries struct {
	Metric map[string]string `json:"metric"`
	Values []SamplePoint     `json:"values"`
}

// InstantQueryRequest configures POST /api/v1/monitoring/query/instant.
type InstantQueryRequest struct {
	DatasourceID   string    `json:"datasource_id,omitempty"`
	Query          string    `json:"query"`
	Time           time.Time `json:"time,omitempty"`
	TimeoutSeconds int       `json:"timeout_seconds,omitempty"`
}

// InstantQueryResult is the response payload for POST /api/v1/monitoring/query/instant.
type InstantQueryResult struct {
	DatasourceID string          `json:"datasource_id"`
	ResultType   string          `json:"result_type"`
	Series       []InstantSeries `json:"series"`
	Warnings     []string        `json:"warnings"`
	DurationMS   int64           `json:"duration_ms"`
}

// RangeQueryRequest configures POST /api/v1/monitoring/query/range.
type RangeQueryRequest struct {
	DatasourceID   string        `json:"datasource_id,omitempty"`
	Query          string        `json:"query"`
	Start          time.Time     `json:"start"`
	End            time.Time     `json:"end"`
	Step           time.Duration `json:"-"`
	MaxDataPoints  int           `json:"max_data_points,omitempty"`
	TimeoutSeconds int           `json:"timeout_seconds,omitempty"`
}

// RangeQueryResult is the response payload for POST /api/v1/monitoring/query/range.
type RangeQueryResult struct {
	DatasourceID string        `json:"datasource_id"`
	ResultType   string        `json:"result_type"`
	StepSeconds  int64         `json:"step_seconds"`
	Start        string        `json:"start"`
	End          string        `json:"end"`
	Series       []RangeSeries `json:"series"`
	Warnings     []string      `json:"warnings"`
	DurationMS   int64         `json:"duration_ms"`
}

// LabelsRequest configures POST /api/v1/monitoring/query/labels.
type LabelsRequest struct {
	DatasourceID    string                `json:"datasource_id,omitempty"`
	Kind            domain.DatasourceKind `json:"kind,omitempty"`
	Match           []string              `json:"match,omitempty"`
	Start           time.Time             `json:"start,omitempty"`
	End             time.Time             `json:"end,omitempty"`
	AllowSystemLogs bool                  `json:"-"`
}

// LabelsResult is the response payload for POST /api/v1/monitoring/query/labels.
type LabelsResult struct {
	DatasourceID string   `json:"datasource_id"`
	Labels       []string `json:"labels"`
	DurationMS   int64    `json:"duration_ms"`
}

// LabelValuesRequest configures POST /api/v1/monitoring/query/label-values.
type LabelValuesRequest struct {
	DatasourceID    string                `json:"datasource_id,omitempty"`
	Kind            domain.DatasourceKind `json:"kind,omitempty"`
	Label           string                `json:"label"`
	Match           []string              `json:"match,omitempty"`
	Start           time.Time             `json:"start,omitempty"`
	End             time.Time             `json:"end,omitempty"`
	Limit           int                   `json:"limit,omitempty"`
	AllowSystemLogs bool                  `json:"-"`
}

// LabelValuesResult is the response payload for POST /api/v1/monitoring/query/label-values.
type LabelValuesResult struct {
	DatasourceID string   `json:"datasource_id"`
	Label        string   `json:"label"`
	Values       []string `json:"values"`
	DurationMS   int64    `json:"duration_ms"`
}

// SeriesRequest configures POST /api/v1/monitoring/query/series.
type SeriesRequest struct {
	DatasourceID string    `json:"datasource_id,omitempty"`
	Match        []string  `json:"match"`
	Start        time.Time `json:"start,omitempty"`
	End          time.Time `json:"end,omitempty"`
	Limit        int       `json:"limit,omitempty"`
}

// SeriesResult is the response payload for POST /api/v1/monitoring/query/series.
type SeriesResult struct {
	DatasourceID string              `json:"datasource_id"`
	Series       []map[string]string `json:"series"`
	Truncated    bool                `json:"truncated"`
	DurationMS   int64               `json:"duration_ms"`
}

// NormalizedLogEntry matches api.LogEntryDTO 1:1 so raw VictoriaLogs and Loki queries
// return a uniform log row contract to the frontend.
type NormalizedLogEntry struct {
	Timestamp   string            `json:"timestamp"`
	Message     string            `json:"message"`
	SourceType  string            `json:"source_type"`
	Severity    string            `json:"severity"`
	Facility    string            `json:"facility"`
	Topic       string            `json:"topic"`
	Topics      []string          `json:"topics"`
	DeviceID    string            `json:"device_id,omitempty"`
	Hostname    string            `json:"hostname"`
	Vendor      string            `json:"vendor"`
	SourceIP    string            `json:"source_ip,omitempty"`
	AppName     string            `json:"app_name,omitempty"`
	Protocol    string            `json:"protocol,omitempty"`
	StreamID    string            `json:"stream_id,omitempty"`
	ExtraFields map[string]string `json:"extra_fields,omitempty"`
}

// RawLogsQueryRequest configures POST /api/v1/monitoring/query/logs.
type RawLogsQueryRequest struct {
	DatasourceID    string    `json:"datasource_id,omitempty"`
	Query           string    `json:"query"`
	Start           time.Time `json:"start"`
	End             time.Time `json:"end"`
	Limit           int       `json:"limit,omitempty"`
	Direction       string    `json:"direction,omitempty"` // "desc" (default) | "asc"
	AllowSystemLogs bool      `json:"-"`
	TimeoutSeconds  int       `json:"timeout_seconds,omitempty"`
}

// RawLogsQueryResult is the response payload for POST /api/v1/monitoring/query/logs.
type RawLogsQueryResult struct {
	DatasourceID   string                `json:"datasource_id"`
	DatasourceType domain.DatasourceType `json:"datasource_type"`
	Entries        []NormalizedLogEntry  `json:"entries"`
	Count          int                   `json:"count"`
	HasMore        bool                  `json:"has_more"`
	Truncated      bool                  `json:"truncated"`
	DurationMS     int64                 `json:"duration_ms"`
	Start          string                `json:"start"`
	End            string                `json:"end"`
}

// DraftDatasourceTestInput carries an unsaved datasource payload for connectivity testing,
// optionally referencing an existing non-system datasource to reuse its stored secret.
type DraftDatasourceTestInput struct {
	DatasourceID string
	Datasource   domain.MonitoringDatasource
	Secrets      *domain.DatasourceAuthSecrets
	ClearSecret  bool
}
