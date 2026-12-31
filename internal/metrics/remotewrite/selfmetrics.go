package remotewrite

import (
	"bytes"
	"context"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lollinoo/theia/internal/observability"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

const (
	DefaultSelfMetricsInterval = 15 * time.Second
	DefaultSelfMetricsJob      = "theia-backend"
	DefaultSelfMetricsInstance = "theia-backend:8080"
)

// SelfMetricsConfig configures periodic self-metrics remote_write pushing.
type SelfMetricsConfig struct {
	Sink     Sink
	Registry *observability.Registry
	Pools    []observability.DatabasePool
	Interval time.Duration
	Job      string
	Instance string
}

// SelfMetricsPusher periodically scrapes observability.MarshalExposition,
// converts all families to Remote Write samples, and enqueues them non-blockingly.
type SelfMetricsPusher struct {
	sink     Sink
	registry *observability.Registry
	pools    []observability.DatabasePool
	interval time.Duration
	job      string
	instance string

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewSelfMetricsPusher constructs a SelfMetricsPusher with defaults applied.
func NewSelfMetricsPusher(cfg SelfMetricsConfig) *SelfMetricsPusher {
	reg := cfg.Registry
	if reg == nil {
		reg = observability.Default()
	}
	interval := cfg.Interval
	if interval <= 0 {
		interval = DefaultSelfMetricsInterval
	}
	job := strings.TrimSpace(cfg.Job)
	if job == "" {
		job = DefaultSelfMetricsJob
	}
	instance := strings.TrimSpace(cfg.Instance)
	if instance == "" {
		if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
			instance = strings.TrimSpace(host) + ":8080"
		} else {
			instance = DefaultSelfMetricsInstance
		}
	}

	return &SelfMetricsPusher{
		sink:     cfg.Sink,
		registry: reg,
		pools:    append([]observability.DatabasePool(nil), cfg.Pools...),
		interval: interval,
		job:      job,
		instance: instance,
	}
}

// Start begins periodic self-metrics pushing (including an initial push).
func (p *SelfMetricsPusher) Start(ctx context.Context) {
	if p == nil || p.sink == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	p.started = true
	p.cancel = cancel
	p.done = done
	p.mu.Unlock()

	go func() {
		defer close(done)
		p.PushOnce()

		ticker := time.NewTicker(p.interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				p.PushOnce()
			}
		}
	}()
}

// Stop implements the no-arg runtimeChild.stopper contract and waits for the loop to exit.
func (p *SelfMetricsPusher) Stop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	cancel := p.cancel
	done := p.done
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// PushOnce scrapes observability.MarshalExposition, converts all metric families
// plus synthetic up/scrape_duration_seconds into samples, and enqueues them.
func (p *SelfMetricsPusher) PushOnce() {
	if p == nil || p.sink == nil {
		return
	}

	start := time.Now()
	raw, err := observability.MarshalExposition(p.registry, p.pools...)
	scrapeDuration := time.Since(start).Seconds()
	tsMs := time.Now().UnixMilli()

	if err != nil {
		p.sink.Enqueue(p.syntheticSamples(0, scrapeDuration, tsMs))
		return
	}

	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, parseErr := parser.TextToMetricFamilies(bytes.NewReader(raw))
	if parseErr != nil {
		p.sink.Enqueue(p.syntheticSamples(0, scrapeDuration, tsMs))
		return
	}

	samples := make([]Sample, 0, len(families)*4+2)
	for _, fam := range families {
		samples = p.appendFamilySamples(samples, fam, tsMs)
	}
	samples = append(samples, p.syntheticSamples(1, scrapeDuration, tsMs)...)
	p.sink.Enqueue(samples)
}

func (p *SelfMetricsPusher) appendFamilySamples(dst []Sample, fam *dto.MetricFamily, tsMs int64) []Sample {
	if fam == nil {
		return dst
	}
	name := fam.GetName()
	if name == "" {
		return dst
	}

	switch fam.GetType() {
	case dto.MetricType_COUNTER:
		for _, m := range fam.GetMetric() {
			if c := m.GetCounter(); c != nil {
				dst = append(dst, Sample{
					Labels:      p.buildLabels(name, m.GetLabel()),
					Value:       c.GetValue(),
					TimestampMs: tsMs,
				})
			}
		}

	case dto.MetricType_GAUGE:
		for _, m := range fam.GetMetric() {
			if g := m.GetGauge(); g != nil {
				dst = append(dst, Sample{
					Labels:      p.buildLabels(name, m.GetLabel()),
					Value:       g.GetValue(),
					TimestampMs: tsMs,
				})
			}
		}

	case dto.MetricType_UNTYPED:
		for _, m := range fam.GetMetric() {
			if u := m.GetUntyped(); u != nil {
				dst = append(dst, Sample{
					Labels:      p.buildLabels(name, m.GetLabel()),
					Value:       u.GetValue(),
					TimestampMs: tsMs,
				})
			}
		}

	case dto.MetricType_HISTOGRAM:
		for _, m := range fam.GetMetric() {
			h := m.GetHistogram()
			if h == nil {
				continue
			}
			for _, b := range h.GetBucket() {
				if math.IsInf(b.GetUpperBound(), 1) {
					continue
				}
				dst = append(dst, Sample{
					Labels:      p.buildLabels(name+"_bucket", m.GetLabel(), Label{Name: "le", Value: strconv.FormatFloat(b.GetUpperBound(), 'g', -1, 64)}),
					Value:       float64(b.GetCumulativeCount()),
					TimestampMs: tsMs,
				})
			}
			// expfmt.TextParser stores +Inf in SampleCount rather than Bucket; emit explicitly for histogram_quantile parity.
			dst = append(dst, Sample{
				Labels:      p.buildLabels(name+"_bucket", m.GetLabel(), Label{Name: "le", Value: "+Inf"}),
				Value:       float64(h.GetSampleCount()),
				TimestampMs: tsMs,
			})
			dst = append(dst, Sample{
				Labels:      p.buildLabels(name+"_sum", m.GetLabel()),
				Value:       h.GetSampleSum(),
				TimestampMs: tsMs,
			})
			dst = append(dst, Sample{
				Labels:      p.buildLabels(name+"_count", m.GetLabel()),
				Value:       float64(h.GetSampleCount()),
				TimestampMs: tsMs,
			})
		}

	case dto.MetricType_SUMMARY:
		for _, m := range fam.GetMetric() {
			s := m.GetSummary()
			if s == nil {
				continue
			}
			for _, q := range s.GetQuantile() {
				dst = append(dst, Sample{
					Labels:      p.buildLabels(name, m.GetLabel(), Label{Name: "quantile", Value: strconv.FormatFloat(q.GetQuantile(), 'g', -1, 64)}),
					Value:       q.GetValue(),
					TimestampMs: tsMs,
				})
			}
			dst = append(dst, Sample{
				Labels:      p.buildLabels(name+"_sum", m.GetLabel()),
				Value:       s.GetSampleSum(),
				TimestampMs: tsMs,
			})
			dst = append(dst, Sample{
				Labels:      p.buildLabels(name+"_count", m.GetLabel()),
				Value:       float64(s.GetSampleCount()),
				TimestampMs: tsMs,
			})
		}
	}

	return dst
}

func (p *SelfMetricsPusher) buildLabels(metricName string, pairs []*dto.LabelPair, extra ...Label) []Label {
	labels := make([]Label, 0, len(pairs)+len(extra)+3)
	labels = append(labels, Label{Name: "__name__", Value: metricName})
	for _, pair := range pairs {
		k := pair.GetName()
		v := pair.GetValue()
		if k == "" || v == "" {
			continue
		}
		if k == "job" || k == "instance" {
			k = "exported_" + k
		}
		labels = append(labels, Label{Name: k, Value: v})
	}
	labels = append(labels, extra...)
	labels = append(labels,
		Label{Name: "job", Value: p.job},
		Label{Name: "instance", Value: p.instance},
	)
	return labels
}

func (p *SelfMetricsPusher) syntheticSamples(upVal, scrapeDuration float64, tsMs int64) []Sample {
	return []Sample{
		{
			Labels: []Label{
				{Name: "__name__", Value: "up"},
				{Name: "job", Value: p.job},
				{Name: "instance", Value: p.instance},
			},
			Value:       upVal,
			TimestampMs: tsMs,
		},
		{
			Labels: []Label{
				{Name: "__name__", Value: "scrape_duration_seconds"},
				{Name: "job", Value: p.job},
				{Name: "instance", Value: p.instance},
			},
			Value:       scrapeDuration,
			TimestampMs: tsMs,
		},
	}
}
