package victorialogs

// This file defines canonical VictoriaLogs ingestion, query, aggregation, and tail contracts.

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/observability"
)

const (
	// Canonical source_type values shared across syslog, backend app logs, API, and UI.
	SourceTypeSyslog       = "syslog"
	SourceTypeTheiaBackend = "theia_backend"

	// VictoriaLogs JSONLine ingestion parameters.
	StreamFields = "source_type,vendor,device_id"
	TimeField    = "_time"
	MsgField     = "_msg"

	// Canonical severity values.
	SeverityCritical = "critical"
	SeverityError    = "error"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
	SeverityDebug    = "debug"

	// Writer defaults matching M1 remotewrite hardening bounds.
	DefaultBatchSize            = 1000
	DefaultMaxBatchBytes        = 1 << 20 // 1 MiB uncompressed JSONLine ceiling
	DefaultFlushInterval        = 1 * time.Second
	DefaultQueueCapacity        = 50000
	DefaultRequestTimeout       = 5 * time.Second
	DefaultMaxRetries           = 3
	DefaultInitialBackoff       = 200 * time.Millisecond
	DefaultMaxBackoff           = 2 * time.Second
	DefaultShutdownFlushTimeout = 4 * time.Second
	MaxShutdownFlushTimeout     = 4 * time.Second

	// Client defaults for LogsQL query and live tail endpoints.
	DefaultQueryTimeout        = 15 * time.Second
	MaxQueryTimeout            = 60 * time.Second
	DefaultTailHeaderTimeout   = 10 * time.Second
	DefaultMaxResponseBytes    = 16 << 20 // 16 MiB
	DefaultQueryLimit          = 200
	MaxQueryLimit              = 2000
	DefaultTailStartOffset     = 30 * time.Second
	MaxTailStartOffset         = 15 * time.Minute
	DefaultTailRefreshInterval = 1 * time.Second
	MinTailRefreshInterval     = 500 * time.Millisecond
	MaxTailRefreshInterval     = 5 * time.Second
)

// LogEntry is the canonical VictoriaLogs JSONLine record used for both ingestion and query parsing.
type LogEntry struct {
	Timestamp   time.Time         `json:"_time"`
	Message     string            `json:"_msg"`
	SourceType  string            `json:"source_type"`
	Vendor      string            `json:"vendor,omitempty"`
	DeviceID    string            `json:"device_id,omitempty"`
	Hostname    string            `json:"hostname,omitempty"`
	SourceIP    string            `json:"source_ip,omitempty"`
	Severity    string            `json:"severity,omitempty"`
	Facility    string            `json:"facility,omitempty"`
	Topic       string            `json:"topic,omitempty"`
	Topics      string            `json:"topics,omitempty"`
	AppName     string            `json:"app_name,omitempty"`
	Protocol    string            `json:"protocol,omitempty"`
	Format      string            `json:"format,omitempty"`
	StreamID    string            `json:"_stream_id,omitempty"`
	ExtraFields map[string]string `json:"-"`
}

// TopicsList returns the non-empty topic tokens parsed from the comma-joined Topics field.
func (e LogEntry) TopicsList() []string {
	if strings.TrimSpace(e.Topics) == "" {
		if t := strings.TrimSpace(e.Topic); t != "" {
			return []string{t}
		}
		return []string{}
	}
	parts := strings.Split(e.Topics, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// Sink accepts log entries for asynchronous VictoriaLogs delivery.
type Sink interface {
	Enqueue(entries []LogEntry)
}

// WriterConfig configures the asynchronous gzipped JSONLine VictoriaLogs batch writer.
type WriterConfig struct {
	EndpointURL          string
	BatchSize            int
	MaxBatchBytes        int
	FlushInterval        time.Duration
	QueueCapacity        int
	RequestTimeout       time.Duration
	MaxRetries           int
	InitialBackoff       time.Duration
	MaxBackoff           time.Duration
	ShutdownFlushTimeout time.Duration
	HTTPClient           *http.Client
	Registry             *observability.Registry
}

// DefaultWriterConfig returns a WriterConfig populated with production defaults.
func DefaultWriterConfig(endpointURL string) WriterConfig {
	return WriterConfig{
		EndpointURL:          endpointURL,
		BatchSize:            DefaultBatchSize,
		MaxBatchBytes:        DefaultMaxBatchBytes,
		FlushInterval:        DefaultFlushInterval,
		QueueCapacity:        DefaultQueueCapacity,
		RequestTimeout:       DefaultRequestTimeout,
		MaxRetries:           DefaultMaxRetries,
		InitialBackoff:       DefaultInitialBackoff,
		MaxBackoff:           DefaultMaxBackoff,
		ShutdownFlushTimeout: DefaultShutdownFlushTimeout,
		Registry:             observability.Default(),
	}
}

// WithDefaults fills unset fields with production defaults and caps ShutdownFlushTimeout.
func (c WriterConfig) WithDefaults() WriterConfig {
	c.EndpointURL = strings.TrimSpace(c.EndpointURL)
	if c.BatchSize <= 0 {
		c.BatchSize = DefaultBatchSize
	}
	if c.MaxBatchBytes <= 0 {
		c.MaxBatchBytes = DefaultMaxBatchBytes
	}
	if c.FlushInterval <= 0 {
		c.FlushInterval = DefaultFlushInterval
	}
	if c.QueueCapacity <= 0 {
		c.QueueCapacity = DefaultQueueCapacity
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = DefaultRequestTimeout
	}
	if c.InitialBackoff <= 0 {
		c.InitialBackoff = DefaultInitialBackoff
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = DefaultMaxBackoff
	}
	if c.MaxBackoff < c.InitialBackoff {
		c.MaxBackoff = c.InitialBackoff
	}
	if c.ShutdownFlushTimeout <= 0 {
		c.ShutdownFlushTimeout = DefaultShutdownFlushTimeout
	}
	if c.ShutdownFlushTimeout > MaxShutdownFlushTimeout {
		c.ShutdownFlushTimeout = MaxShutdownFlushTimeout
	}
	if c.Registry == nil {
		c.Registry = observability.Default()
	}
	return c
}

// Validate checks that required fields and bounds are valid.
func (c WriterConfig) Validate() error {
	if err := validateHTTPBaseURL(c.EndpointURL, "victorialogs endpoint URL"); err != nil {
		return err
	}
	if c.MaxRetries < 0 {
		return errors.New("victorialogs max retries must be >= 0")
	}
	return nil
}

// ClientConfig configures the VictoriaLogs LogsQL query and live tail HTTP client.
type ClientConfig struct {
	BaseURL           string
	QueryTimeout      time.Duration
	TailHeaderTimeout time.Duration
	MaxResponseBytes  int64
	HTTPClient        *http.Client
	TailHTTPClient    *http.Client
}

// DefaultClientConfig returns a ClientConfig populated with production defaults.
func DefaultClientConfig(baseURL string) ClientConfig {
	return ClientConfig{
		BaseURL:           baseURL,
		QueryTimeout:      DefaultQueryTimeout,
		TailHeaderTimeout: DefaultTailHeaderTimeout,
		MaxResponseBytes:  DefaultMaxResponseBytes,
	}
}

// WithDefaults fills unset fields with production defaults and caps QueryTimeout.
func (c ClientConfig) WithDefaults() ClientConfig {
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if c.QueryTimeout <= 0 {
		c.QueryTimeout = DefaultQueryTimeout
	}
	if c.QueryTimeout > MaxQueryTimeout {
		c.QueryTimeout = MaxQueryTimeout
	}
	if c.TailHeaderTimeout <= 0 {
		c.TailHeaderTimeout = DefaultTailHeaderTimeout
	}
	if c.MaxResponseBytes <= 0 {
		c.MaxResponseBytes = DefaultMaxResponseBytes
	}
	return c
}

// Validate checks that BaseURL is a valid http/https URL without query or fragment.
func (c ClientConfig) Validate() error {
	return validateHTTPBaseURL(c.BaseURL, "victorialogs base URL")
}

func validateHTTPBaseURL(raw, label string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("%s is required", label)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid %s: %w", label, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%s must use http or https scheme, got %q", label, parsed.Scheme)
	}
	if parsed.Hostname() == "" {
		return fmt.Errorf("%s must include a host", label)
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return fmt.Errorf("%s must not include query parameters or fragments", label)
	}
	return nil
}

// LogQueryFilter specifies structured, injection-safe filter predicates for LogsQL queries.
type LogQueryFilter struct {
	SourceTypes  []string
	DeviceIDs    []string
	Vendors      []string
	Severities   []string
	Topics       []string
	SourceIP     string
	Search       string
	IncludeRegex string
	ExcludeRegex string
}

// LogSummaryCounts holds aggregate severity counts for a filtered log window.
type LogSummaryCounts struct {
	Filtered      int64            `json:"filtered"`
	CriticalError int64            `json:"critical_error"`
	Warning       int64            `json:"warning"`
	BySeverity    map[string]int64 `json:"by_severity"`
}

// QueryRequest configures a VictoriaLogs /select/logsql/query execution.
type QueryRequest struct {
	Filter    LogQueryFilter
	Start     time.Time
	End       time.Time
	Limit     int
	Direction string // "desc" (default) | "asc"
}

// QueryMeta contains execution metadata returned alongside streamed query rows.
type QueryMeta struct {
	DurationMS int64
	HasMore    bool
	Truncated  bool
}

// QueryResult contains materialized log entries and execution metadata.
type QueryResult struct {
	Entries    []LogEntry
	DurationMS int64
	HasMore    bool
	Truncated  bool
}

// HitsRequest configures a VictoriaLogs /select/logsql/hits histogram query.
type HitsRequest struct {
	Filter    LogQueryFilter
	Start     time.Time
	End       time.Time
	Step      time.Duration
	GroupBy   string // "topic" | "severity" | "device_id" | "vendor"
	MaxSeries int
}

// HitsSeries is one grouped time-bucketed count series returned by /select/logsql/hits.
type HitsSeries struct {
	Key    string
	Values []int64
	Total  int64
}

// HitsResult contains histogram timestamps and grouped series.
type HitsResult struct {
	Timestamps []time.Time
	Series     []HitsSeries
}

// TopStatsRequest configures a top-N stats query over an allowlisted field.
type TopStatsRequest struct {
	Filter LogQueryFilter
	Start  time.Time
	End    time.Time
	Field  string // "topic" | "device_id" | "severity" | "vendor"
	Limit  int
}

// StatBucket is a single key/count aggregation bucket.
type StatBucket struct {
	Key   string
	Count int64
}

// FieldValuesRequest configures a /select/logsql/field_values facet lookup.
type FieldValuesRequest struct {
	Filter LogQueryFilter
	Start  time.Time
	End    time.Time
	Field  string // "topic" | "vendor" | "severity"
	Limit  int
}

// FacetValue is a distinct field value and hit count returned by /select/logsql/field_values.
type FacetValue struct {
	Value string
	Hits  int64
}

// TailRequest configures a streaming VictoriaLogs /select/logsql/tail subscription.
type TailRequest struct {
	Filter          LogQueryFilter
	StartOffset     time.Duration
	RefreshInterval time.Duration
}
