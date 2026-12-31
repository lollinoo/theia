package remotewrite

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
	DefaultBatchSize            = 2000
	DefaultMaxBatchBytes        = 1 << 20 // 1 MiB uncompressed protobuf ceiling
	DefaultFlushInterval        = 2 * time.Second
	DefaultQueueCapacity        = 100000
	DefaultRequestTimeout       = 5 * time.Second
	DefaultMaxRetries           = 3
	DefaultInitialBackoff       = 200 * time.Millisecond
	DefaultMaxBackoff           = 2 * time.Second
	DefaultShutdownFlushTimeout = 4 * time.Second
	MaxShutdownFlushTimeout     = 4 * time.Second
)

// Label is a Prometheus key-value label pair.
type Label struct {
	Name  string
	Value string
}

// Sample is a single metric data point encoded into a Remote Write v1 TimeSeries.
type Sample struct {
	Labels      []Label
	Value       float64
	TimestampMs int64
}

// Sink accepts metric samples for asynchronous remote_write delivery.
type Sink interface {
	Enqueue(samples []Sample)
}

// Config configures the asynchronous Remote Write v1 batch writer.
type Config struct {
	EndpointURL          string
	BearerToken          string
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

// DefaultConfig returns a Config populated with production defaults.
func DefaultConfig(endpointURL string) Config {
	return Config{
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

func (c Config) withDefaults() Config {
	c.EndpointURL = strings.TrimSpace(c.EndpointURL)
	c.BearerToken = strings.TrimSpace(c.BearerToken)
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
func (c Config) Validate() error {
	endpoint := strings.TrimSpace(c.EndpointURL)
	if endpoint == "" {
		return errors.New("remote_write endpoint URL is required")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("invalid remote_write endpoint URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("remote_write endpoint URL must use http or https scheme, got %q", parsed.Scheme)
	}
	if parsed.Hostname() == "" {
		return errors.New("remote_write endpoint URL must include a host")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return errors.New("remote_write endpoint URL must not include query parameters or fragments")
	}
	if c.MaxRetries < 0 {
		return errors.New("remote_write max retries must be >= 0")
	}
	return nil
}
