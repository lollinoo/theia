package scalelab

// This file defines types behavior for its package.

import "time"

// Profile represents profile data used by the package.
type Profile struct {
	Name                 string        `json:"name"`
	DeviceCount          int           `json:"device_count"`
	PerformanceInterval  time.Duration `json:"performance_interval"`
	OperationalInterval  time.Duration `json:"operational_interval"`
	StaticInterval       time.Duration `json:"static_interval"`
	DefaultReplayPasses  int           `json:"default_replay_passes"`
	DefaultBurstAdds     int           `json:"default_burst_adds"`
	DefaultUnresolvedAdd int           `json:"default_unresolved_add"`
}

// Scenario represents scenario data used by the package.
type Scenario struct {
	Name                     string        `json:"name"`
	Duration                 time.Duration `json:"duration"`
	ReplayPasses             int           `json:"replay_passes"`
	DatabaseSlowdown         time.Duration `json:"database_slowdown"`
	SNMPTimeoutRate          float64       `json:"snmp_timeout_rate"`
	BurstAdds                int           `json:"burst_adds"`
	BurstUnresolvedNeighbors int           `json:"burst_unresolved_neighbors"`
}

// ReplayObservation represents replay observation data used by the package.
type ReplayObservation struct {
	LocalDeviceID  string `json:"local_device_id"`
	RemoteIdentity string `json:"remote_identity"`
	RemoteDeviceID string `json:"remote_device_id,omitempty"`
	LocalPort      string `json:"local_port"`
	RemotePort     string `json:"remote_port"`
	Protocol       string `json:"protocol"`
	SelfNeighbor   bool   `json:"self_neighbor,omitempty"`
}

// ReplayFixture represents replay fixture data used by the package.
type ReplayFixture struct {
	Name         string              `json:"name"`
	Observations []ReplayObservation `json:"observations"`
}

// LatencySummary represents latency summary data used by the package.
type LatencySummary struct {
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	P99Ms float64 `json:"p99_ms"`
	MaxMs float64 `json:"max_ms"`
}

// ReplayReport represents replay report data used by the package.
type ReplayReport struct {
	FixtureName       string         `json:"fixture_name"`
	ObservationCount  int            `json:"observation_count"`
	ResolvedCount     int            `json:"resolved_count"`
	UnresolvedCount   int            `json:"unresolved_count"`
	SelfNeighborCount int            `json:"self_neighbor_count"`
	LinkEvents        map[string]int `json:"link_events"`
	Latency           LatencySummary `json:"latency"`
}

// WorkloadReport represents workload report data used by the package.
type WorkloadReport struct {
	PerformanceTasksPerMinute float64 `json:"performance_tasks_per_minute"`
	OperationalTasksPerMinute float64 `json:"operational_tasks_per_minute"`
	StaticTasksPerMinute      float64 `json:"static_tasks_per_minute"`
	BurstAdds                 int     `json:"burst_adds"`
	BurstUnresolvedNeighbors  int     `json:"burst_unresolved_neighbors"`
}

// MonitoringBenchmarkOptions configures the in-process native monitoring benchmark suite.
type MonitoringBenchmarkOptions struct {
	StaticInterfacesPerDevice  int // default 8 (ether1..6 + sfp-sfpplus1..2)
	DynamicInterfacesPerDevice int // default 16 (<pppoe-user-N> churn)
	MaxInterfaceSeries         int // default 256
	SyslogMessages             int // default max(profile.DeviceCount*2, 1000)
	SpoofFloodIPs              int // default 12000 (> syslog.MaxTrackedIPs to verify LRU cap)
	AlertTicks                 int // default 3
}

// ResourceUsageSummary captures heap and goroutine deltas across a monitoring benchmark run.
type ResourceUsageSummary struct {
	HeapAllocBeforeBytes uint64 `json:"heap_alloc_before_bytes"`
	HeapAllocAfterBytes  uint64 `json:"heap_alloc_after_bytes"`
	HeapDeltaBytes       int64  `json:"heap_delta_bytes"`
	GoroutinesBefore     int    `json:"goroutines_before"`
	GoroutinesAfter      int    `json:"goroutines_after"`
	GoroutineDelta       int    `json:"goroutine_delta"`
}

// RemoteWriteBenchReport summarizes Remote Write v1 throughput, cardinality protection, and drain timing.
type RemoteWriteBenchReport struct {
	Devices                  int            `json:"devices"`
	SamplesEnqueued          int            `json:"samples_enqueued"`
	SamplesWritten           int64          `json:"samples_written"`
	SamplesDropped           int64          `json:"samples_dropped"`
	DynamicInterfacesDropped int            `json:"dynamic_interfaces_dropped"`
	CardinalityDropped       int            `json:"cardinality_dropped"`
	PhysicalUplinksEvicted   int            `json:"physical_uplinks_evicted"`
	BatchesReceived          int64          `json:"batches_received"`
	QueueDepthMax            int64          `json:"queue_depth_max"`
	ThroughputSamplesPerSec  float64        `json:"throughput_samples_per_sec"`
	FlushLatency             LatencySummary `json:"flush_latency"`
	DrainDurationMs          float64        `json:"drain_duration_ms"`
}

// SyslogBenchReport summarizes UDP/TCP syslog ingestion, VictoriaLogs draining, and spoof-flood protections.
type SyslogBenchReport struct {
	UDPFramesSent           int            `json:"udp_frames_sent"`
	TCPFramesSent           int            `json:"tcp_frames_sent"`
	LogsReceived            int64          `json:"logs_received"`
	LogsDropped             int64          `json:"logs_dropped"`
	SpoofFloodIPsSent       int            `json:"spoof_flood_ips_sent"`
	LimiterLenAfterFlood    int            `json:"limiter_len_after_flood"`
	LimiterCap              int            `json:"limiter_cap"`
	RateLimitedDrops        int64          `json:"rate_limited_drops"`
	UnknownIPDrops          int64          `json:"unknown_ip_drops"`
	QueueDepthMax           int64          `json:"queue_depth_max"`
	ThroughputEntriesPerSec float64        `json:"throughput_entries_per_sec"`
	IngestLatency           LatencySummary `json:"ingest_latency"`
	DrainDurationMs         float64        `json:"drain_duration_ms"`
}

// AlertEvalBenchReport summarizes native alert evaluator throughput across built-in rules and silences.
type AlertEvalBenchReport struct {
	RuleCount           int            `json:"rule_count"`
	SeriesPerDeviceRule int            `json:"series_per_device_rule"`
	SilenceCount        int            `json:"silence_count"`
	Ticks               int            `json:"ticks"`
	FiringInstances     int            `json:"firing_instances"`
	SilencedInstances   int            `json:"silenced_instances"`
	EvalLatency         LatencySummary `json:"eval_latency"`
}

// MonitoringAssertion records the pass/fail result of a single bounded scale invariant.
type MonitoringAssertion struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Details string `json:"details"`
}

// MonitoringBenchmarkReport aggregates all native monitoring sub-benchmarks and bounded assertions.
type MonitoringBenchmarkReport struct {
	RemoteWrite RemoteWriteBenchReport `json:"remote_write"`
	Syslog      SyslogBenchReport      `json:"syslog"`
	Alerting    AlertEvalBenchReport   `json:"alerting"`
	Resources   ResourceUsageSummary   `json:"resources"`
	Passed      bool                   `json:"passed"`
	Assertions  []MonitoringAssertion  `json:"assertions"`
}

// LabReport represents lab report data used by the package.
type LabReport struct {
	Profile    Profile                    `json:"profile"`
	Scenario   Scenario                   `json:"scenario"`
	Workload   WorkloadReport             `json:"workload"`
	Replay     ReplayReport               `json:"replay"`
	Monitoring *MonitoringBenchmarkReport `json:"monitoring,omitempty"`
}
