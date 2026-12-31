package remotewrite

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/observability"
	dto "github.com/prometheus/client_model/go"
)

type captureSink struct {
	mu      sync.Mutex
	batches [][]Sample
}

func (s *captureSink) Enqueue(samples []Sample) {
	cp := make([]Sample, len(samples))
	copy(cp, samples)
	s.mu.Lock()
	s.batches = append(s.batches, cp)
	s.mu.Unlock()
}

func (s *captureSink) allSamples() []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Sample
	for _, b := range s.batches {
		out = append(out, b...)
	}
	return out
}

func (s *captureSink) batchCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.batches)
}

func TestSelfMetricsPusher_PushOnceEmitsRuntimeCustomHistogramAndSynthetic(t *testing.T) {
	reg := observability.NewRegistry()
	reg.SetRemoteWriteQueueDepth(7)
	reg.AddRemoteWriteSamplesWritten(42)
	reg.ObserveRemoteWriteFlush("success", 120*time.Millisecond, 1024)

	sink := &captureSink{}
	pusher := NewSelfMetricsPusher(SelfMetricsConfig{
		Sink:     sink,
		Registry: reg,
		Job:      "theia-backend",
		Instance: "theia-test:8080",
	})
	pusher.PushOnce()

	samples := sink.allSamples()
	if len(samples) == 0 {
		t.Fatal("PushOnce emitted 0 samples")
	}

	byName := samplesByName(samples)
	required := []string{
		"go_goroutines",
		"go_memstats_gc_cpu_fraction",
		"go_memstats_heap_alloc_bytes",
		"process_cpu_seconds_total",
		"theia_remote_write_queue_depth",
		"theia_remote_write_samples_written_total",
		"theia_remote_write_flush_total",
		"theia_remote_write_flush_duration_seconds_bucket",
		"theia_remote_write_flush_duration_seconds_sum",
		"theia_remote_write_flush_duration_seconds_count",
		"up",
		"scrape_duration_seconds",
	}
	for _, name := range required {
		if len(byName[name]) == 0 {
			t.Fatalf("missing self-metric %q", name)
		}
	}

	// Verify job and instance labels on every emitted sample.
	for _, s := range samples {
		m := sampleLabelMap(s)
		if m["job"] != "theia-backend" {
			t.Fatalf("sample %s job = %q, want theia-backend", m["__name__"], m["job"])
		}
		if m["instance"] != "theia-test:8080" {
			t.Fatalf("sample %s instance = %q, want theia-test:8080", m["__name__"], m["instance"])
		}
	}

	// Verify synthetic up and scrape_duration_seconds values.
	if got := byName["up"][0].Value; got != 1 {
		t.Fatalf("up = %v, want 1", got)
	}
	if got := byName["scrape_duration_seconds"][0].Value; got < 0 {
		t.Fatalf("scrape_duration_seconds = %v, want >= 0", got)
	}

	// Verify explicit +Inf histogram bucket matches _count.
	var foundInf bool
	for _, b := range byName["theia_remote_write_flush_duration_seconds_bucket"] {
		m := sampleLabelMap(b)
		if m["result"] == "success" && m["le"] == "+Inf" {
			foundInf = true
			if b.Value != 1 {
				t.Fatalf("+Inf bucket value = %v, want 1", b.Value)
			}
		}
	}
	if !foundInf {
		t.Fatal("missing explicit le=+Inf bucket for theia_remote_write_flush_duration_seconds_bucket")
	}
}

func TestSelfMetricsPusher_RenamesCollidingLabelsAndDeduplicatesInfBucket(t *testing.T) {
	pusher := NewSelfMetricsPusher(SelfMetricsConfig{
		Sink:     &captureSink{},
		Job:      "theia-backend",
		Instance: "backend-1:8080",
	})

	jobKey, jobVal := "job", "upstream-job"
	instKey, instVal := "instance", "upstream-inst"
	famName := "theia_custom_latency_seconds"
	famType := dto.MetricType_HISTOGRAM
	sampleCount := uint64(3)
	sampleSum := 1.5
	b1, c1 := 0.5, uint64(2)
	bInf, cInf := math.Inf(1), uint64(3)

	fam := &dto.MetricFamily{
		Name: &famName,
		Type: &famType,
		Metric: []*dto.Metric{{
			Label: []*dto.LabelPair{
				{Name: &jobKey, Value: &jobVal},
				{Name: &instKey, Value: &instVal},
			},
			Histogram: &dto.Histogram{
				SampleCount: &sampleCount,
				SampleSum:   &sampleSum,
				Bucket: []*dto.Bucket{
					{UpperBound: &b1, CumulativeCount: &c1},
					{UpperBound: &bInf, CumulativeCount: &cInf},
				},
			},
		}},
	}

	samples := pusher.appendFamilySamples(nil, fam, 1700000000000)
	byName := samplesByName(samples)
	buckets := byName[famName+"_bucket"]
	if len(buckets) != 2 {
		t.Fatalf("buckets len = %d, want 2 (0.5 and single +Inf)", len(buckets))
	}

	infCount := 0
	for _, s := range samples {
		m := sampleLabelMap(s)
		if m["job"] != "theia-backend" || m["instance"] != "backend-1:8080" {
			t.Fatalf("target labels overwritten: %+v", m)
		}
		if m["exported_job"] != "upstream-job" || m["exported_instance"] != "upstream-inst" {
			t.Fatalf("colliding labels not renamed to exported_*: %+v", m)
		}
		if m["__name__"] == famName+"_bucket" && m["le"] == "+Inf" {
			infCount++
			if s.Value != 3 {
				t.Fatalf("+Inf bucket value = %v, want 3", s.Value)
			}
		}
	}
	if infCount != 1 {
		t.Fatalf("found %d +Inf buckets, want 1", infCount)
	}
}

func TestSelfMetricsPusher_StartAndStopLifecycle(t *testing.T) {
	sink := &captureSink{}
	pusher := NewSelfMetricsPusher(SelfMetricsConfig{
		Sink:     sink,
		Registry: observability.NewRegistry(),
		Interval: 20 * time.Millisecond,
	})
	if pusher.job != DefaultSelfMetricsJob {
		t.Fatalf("default job = %q, want %q", pusher.job, DefaultSelfMetricsJob)
	}
	if pusher.instance == "" {
		t.Fatal("default instance must be non-empty")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pusher.Start(ctx)
	pusher.Start(ctx) // idempotent

	waitForCondition(t, time.Second, func() bool { return sink.batchCount() >= 2 }, "initial + periodic self-metrics push")
	pusher.Stop()
}
