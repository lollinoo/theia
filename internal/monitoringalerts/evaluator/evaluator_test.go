package evaluator

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/cache"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringalerts/presets"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/ws"
)

func floatPtr(v float64) *float64 { return &v }
func strPtr(v string) *string     { return &v }
func timePtr(v time.Time) *time.Time {
	return &v
}

// --- Test doubles ---

type fakeQueryService struct {
	mu sync.Mutex

	instantFn func(ctx context.Context, req monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error)
	logsFn    func(ctx context.Context, req monitoringquery.RawLogsQueryRequest) (*monitoringquery.RawLogsQueryResult, error)

	instantReqs []monitoringquery.InstantQueryRequest
	logReqs     []monitoringquery.RawLogsQueryRequest
}

func (f *fakeQueryService) InstantQuery(ctx context.Context, req monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
	f.mu.Lock()
	f.instantReqs = append(f.instantReqs, req)
	fn := f.instantFn
	f.mu.Unlock()
	if fn == nil {
		return &monitoringquery.InstantQueryResult{}, nil
	}
	return fn(ctx, req)
}

func (f *fakeQueryService) QueryRawLogs(ctx context.Context, req monitoringquery.RawLogsQueryRequest) (*monitoringquery.RawLogsQueryResult, error) {
	f.mu.Lock()
	f.logReqs = append(f.logReqs, req)
	fn := f.logsFn
	f.mu.Unlock()
	if fn == nil {
		return &monitoringquery.RawLogsQueryResult{}, nil
	}
	return fn(ctx, req)
}

func (f *fakeQueryService) lastLogReq() monitoringquery.RawLogsQueryRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.logReqs) == 0 {
		return monitoringquery.RawLogsQueryRequest{}
	}
	return f.logReqs[len(f.logReqs)-1]
}

type fakeDeviceLookup struct {
	byIP map[string]cache.DeviceIPMatch
	byID map[uuid.UUID]domain.Device
}

func (f *fakeDeviceLookup) LookupDeviceByIP(ip string) (cache.DeviceIPMatch, bool) {
	if f == nil || f.byIP == nil {
		return cache.DeviceIPMatch{}, false
	}
	m, ok := f.byIP[ip]
	return m, ok
}

func (f *fakeDeviceLookup) GetDeviceByID(id uuid.UUID) (domain.Device, bool, error) {
	if f == nil || f.byID == nil {
		return domain.Device{}, false, nil
	}
	d, ok := f.byID[id]
	return d, ok, nil
}

type recordedNotification struct {
	ruleID     string
	inst       domain.AlertInstance
	eventType  string
	channelIDs []string
}

type fakeNotifier struct {
	mu    sync.Mutex
	items []recordedNotification
}

func (f *fakeNotifier) EnqueueAlertNotification(rule domain.AlertRule, inst domain.AlertInstance, eventType string, channelIDs []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append(f.items, recordedNotification{
		ruleID:     rule.ID,
		inst:       cloneAlertInstance(inst),
		eventType:  eventType,
		channelIDs: append([]string(nil), channelIDs...),
	})
}

func (f *fakeNotifier) snapshot() []recordedNotification {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedNotification, len(f.items))
	copy(out, f.items)
	return out
}

type fakePipelineSink struct {
	mu    sync.Mutex
	calls []map[uuid.UUID][]domain.AlertState
}

func (f *fakePipelineSink) SetNativeAlerts(alertsByDevice map[uuid.UUID][]domain.AlertState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make(map[uuid.UUID][]domain.AlertState, len(alertsByDevice))
	for k, v := range alertsByDevice {
		list := make([]domain.AlertState, len(v))
		copy(list, v)
		cp[k] = list
	}
	f.calls = append(f.calls, cp)
}

func (f *fakePipelineSink) latest() (map[uuid.UUID][]domain.AlertState, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return nil, 0
	}
	return f.calls[len(f.calls)-1], len(f.calls)
}

type fakeBroadcaster struct {
	mu   sync.Mutex
	msgs []ws.Message
}

func (f *fakeBroadcaster) Broadcast(msg ws.Message) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, msg)
}

func (f *fakeBroadcaster) events() []ws.MonitoringAlertEventPayload {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []ws.MonitoringAlertEventPayload
	for _, m := range f.msgs {
		if p, ok := m.Payload.(ws.MonitoringAlertEventPayload); ok {
			out = append(out, p)
		}
	}
	return out
}

type fakeAlertRepo struct {
	domain.MonitoringNotificationChannelRepository

	mu               sync.Mutex
	rules            []domain.AlertRule
	silences         []domain.AlertSilence
	instances        map[string]domain.AlertInstance
	listInstancesErr error
	history          []domain.AlertHistoryEvent
	evalStatusErr  map[string]string
	evalStatusAt   map[string]time.Time
	deletedInsts   []string
	upsertCount    int
	deleteCount    int
	historyCount   int
	evalWriteCount int
}

func newFakeAlertRepo() *fakeAlertRepo {
	return &fakeAlertRepo{
		instances:     make(map[string]domain.AlertInstance),
		evalStatusErr: make(map[string]string),
		evalStatusAt:  make(map[string]time.Time),
	}
}

func instMapKey(ruleID, fp string) string { return ruleID + "\x00" + fp }

func (r *fakeAlertRepo) ListAlertRules(_ context.Context, _ domain.AlertRuleListFilter) ([]domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.AlertRule, len(r.rules))
	copy(out, r.rules)
	return out, nil
}
func (r *fakeAlertRepo) GetAlertRuleByID(_ context.Context, id string) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rule := range r.rules {
		if rule.ID == id {
			cp := rule
			return &cp, nil
		}
	}
	return nil, domain.ErrAlertRuleNotFound
}
func (r *fakeAlertRepo) GetAlertRuleByUID(context.Context, string) (*domain.AlertRule, error) {
	return nil, domain.ErrAlertRuleNotFound
}
func (r *fakeAlertRepo) CreateAlertRule(context.Context, *domain.AlertRule) (*domain.AlertRule, error) {
	return nil, nil
}
func (r *fakeAlertRepo) UpdateAlertRule(context.Context, string, *domain.AlertRule) (*domain.AlertRule, error) {
	return nil, nil
}
func (r *fakeAlertRepo) SetAlertRuleEnabled(context.Context, string, bool, *string) (*domain.AlertRule, error) {
	return nil, nil
}
func (r *fakeAlertRepo) UpdateAlertRuleEvalStatus(_ context.Context, ruleID string, evaluatedAt time.Time, evalErr string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evalWriteCount++
	r.evalStatusErr[ruleID] = evalErr
	r.evalStatusAt[ruleID] = evaluatedAt
	return nil
}
func (r *fakeAlertRepo) DeleteAlertRule(context.Context, string) error { return nil }
func (r *fakeAlertRepo) SyncBuiltinAlertRules(context.Context, []domain.AlertRule) error {
	return nil
}

func (r *fakeAlertRepo) ListAlertSilences(context.Context, domain.AlertSilenceListFilter) ([]domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.AlertSilence, len(r.silences))
	copy(out, r.silences)
	return out, nil
}
func (r *fakeAlertRepo) ListActiveAlertSilences(_ context.Context, at time.Time) ([]domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.AlertSilence
	for _, s := range r.silences {
		if s.ExpiredAt == nil && !at.Before(s.StartsAt) && at.Before(s.EndsAt) {
			out = append(out, s)
		}
	}
	return out, nil
}
func (r *fakeAlertRepo) GetAlertSilenceByID(context.Context, string) (*domain.AlertSilence, error) {
	return nil, domain.ErrAlertSilenceNotFound
}
func (r *fakeAlertRepo) CreateAlertSilence(context.Context, *domain.AlertSilence) (*domain.AlertSilence, error) {
	return nil, nil
}
func (r *fakeAlertRepo) ExpireAlertSilence(context.Context, string, time.Time) (*domain.AlertSilence, error) {
	return nil, nil
}
func (r *fakeAlertRepo) DeleteAlertSilence(context.Context, string) error { return nil }

func (r *fakeAlertRepo) ListAlertInstances(_ context.Context, filter domain.AlertInstanceListFilter) ([]domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.listInstancesErr != nil {
		return nil, r.listInstancesErr
	}
	var out []domain.AlertInstance
	for _, inst := range r.instances {
		if len(filter.States) > 0 {
			matched := false
			for _, st := range filter.States {
				if inst.State == st {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, cloneAlertInstance(inst))
	}
	return out, nil
}
func (r *fakeAlertRepo) ListAlertInstancesByRule(_ context.Context, ruleID string) ([]domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.AlertInstance
	for _, inst := range r.instances {
		if inst.RuleID == ruleID {
			out = append(out, cloneAlertInstance(inst))
		}
	}
	return out, nil
}
func (r *fakeAlertRepo) UpsertAlertInstance(_ context.Context, inst *domain.AlertInstance) (*domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.upsertCount++
	cp := cloneAlertInstance(*inst)
	r.instances[instMapKey(inst.RuleID, inst.Fingerprint)] = cp
	ret := cloneAlertInstance(cp)
	return &ret, nil
}
func (r *fakeAlertRepo) DeleteAlertInstance(_ context.Context, ruleID, fingerprint string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleteCount++
	r.deletedInsts = append(r.deletedInsts, instMapKey(ruleID, fingerprint))
	delete(r.instances, instMapKey(ruleID, fingerprint))
	return nil
}
func (r *fakeAlertRepo) MarkAlertInstanceNotified(context.Context, string, string, time.Time) error {
	return nil
}
func (r *fakeAlertRepo) DeleteStaleResolvedAlertInstances(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (r *fakeAlertRepo) AppendAlertHistory(_ context.Context, event *domain.AlertHistoryEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.historyCount++
	r.history = append(r.history, *event)
	return nil
}
func (r *fakeAlertRepo) ListAlertHistory(context.Context, domain.AlertHistoryListFilter) (*domain.AlertHistoryPage, error) {
	return &domain.AlertHistoryPage{}, nil
}
func (r *fakeAlertRepo) PruneAlertHistory(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (r *fakeAlertRepo) writeCounts() (upserts, deletes, history, evalWrites int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.upsertCount, r.deleteCount, r.historyCount, r.evalWriteCount
}

func (r *fakeAlertRepo) historyEvents() []domain.AlertHistoryEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.AlertHistoryEvent, len(r.history))
	copy(out, r.history)
	return out
}

func baseMetricRule(id string, op domain.AlertConditionOperator, threshold float64) domain.AlertRule {
	return domain.AlertRule{
		ID:                    id,
		UID:                   id,
		Name:                  "TestMetricRule",
		RuleGroup:             "theia_device_alerts",
		Kind:                  domain.AlertRuleKindMetric,
		QueryExpr:             "theia_device_cpu_utilization_percent",
		Condition:             domain.AlertCondition{Operator: op, Threshold: floatPtr(threshold)},
		EvalIntervalSeconds:   15,
		ForSeconds:            0,
		ResolveForSeconds:     0,
		RepeatIntervalSeconds: 0,
		Severity:              domain.AlertSeverityCritical,
		Labels:                map[string]string{"team": "noc"},
		Annotations:           map[string]string{"summary": "CPU high on {{ $labels.hostname }} ({{ $value }})"},
		ChannelIDs:            []string{"ch-1"},
		NotifyOnResolve:       true,
		Enabled:               true,
	}
}

// --- 1. Template interpolation tests ---

func TestRenderTemplate_All18PresetAnnotations(t *testing.T) {
	rules, err := presets.BuiltinAlertRules()
	if err != nil {
		t.Fatalf("BuiltinAlertRules: %v", err)
	}
	if len(rules) != 18 {
		t.Fatalf("expected 18 builtin alert rules, got %d", len(rules))
	}

	labels := map[string]string{
		"hostname":         "edge-gw-01",
		"if_name":          "sfp-sfpplus1",
		"operation":        "if_walk",
		"scope":            "topology",
		"mode":             "resync",
		"volatility_class": "essential",
		"collector":        "performance",
	}

	wantByUID := map[string]string{
		"builtin-alert-device-down":                 "Device edge-gw-01 is down",
		"builtin-alert-high-cpu":                    "High CPU on edge-gw-01",
		"builtin-alert-link-down":                   "Interface sfp-sfpplus1 down on edge-gw-01",
		"builtin-alert-high-link-utilization":       "High utilization on sfp-sfpplus1 of edge-gw-01",
		"builtin-alert-bulk-operation-rejections":   "Bulk if_walk requests are being rejected",
		"builtin-alert-bulk-operation-saturated":    "Bulk if_walk concurrency is saturated",
		"builtin-alert-websocket-backpressure":      "WebSocket backpressure is dropping topology messages",
		"builtin-alert-websocket-resync-required":   "WebSocket clients require repeated topology resyncs",
		"builtin-alert-runtime-recovery-failures":   "Runtime recovery is failing in resync mode",
		"builtin-alert-runtime-ack-lag-high":        "Runtime ACK lag p95 is above 32 versions",
		"builtin-alert-polling-essential-overloaded": "Essential polling lane is overloaded",
		"builtin-alert-polling-deadline-misses":     "Essential polling deadlines are being missed",
		"builtin-alert-polling-failures-high":       "Polling failures are elevated for essential tasks",
		"builtin-alert-scheduler-queue-lag-high":    "Scheduler essential queue lag is high",
		"builtin-alert-scheduler-backpressure":      "Scheduler essential backpressure is recurring",
		"builtin-alert-scheduler-task-duration-high": "Scheduler essential task duration is high",
		"builtin-alert-snmp-bulk-walk-errors":       "SNMP if_walk failures detected for performance",
		"builtin-alert-snmp-bulk-walk-slow":         "SNMP if_walk latency is high for performance",
	}

	for _, rule := range rules {
		t.Run(rule.UID, func(t *testing.T) {
			_, summary, _ := renderRuleAnnotations(rule, labels, floatPtr(42))
			if strings.Contains(summary, "{{") || strings.Contains(summary, "}}") {
				t.Fatalf("unexpanded placeholder in summary %q", summary)
			}
			want, ok := wantByUID[rule.UID]
			if !ok {
				t.Fatalf("unexpected builtin rule UID %q", rule.UID)
			}
			if summary != want {
				t.Fatalf("summary = %q, want %q", summary, want)
			}
		})
	}
}

func TestRenderTemplate_ValueWhitespaceMissingAndEdgeCases(t *testing.T) {
	labels := map[string]string{"hostname": "core-01", "if_name": "ether1"}
	tests := []struct {
		name   string
		tmpl   string
		labels map[string]string
		value  *float64
		want   string
	}{
		{name: "integer value", tmpl: "val={{ $value }}", value: floatPtr(90), want: "val=90"},
		{name: "decimal rounded 2dp", tmpl: "val={{ $value }}", value: floatPtr(87.346), want: "val=87.35"},
		{name: "zero value", tmpl: "val={{ $value }}", value: floatPtr(0), want: "val=0"},
		{name: "nil value expands empty", tmpl: "val={{ $value }}", value: nil, want: "val="},
		{name: "NaN value expands empty", tmpl: "val={{ $value }}", value: floatPtr(math.NaN()), want: "val="},
		{name: "Inf value expands empty", tmpl: "val={{ $value }}", value: floatPtr(math.Inf(1)), want: "val="},
		{name: "tiny value scientific", tmpl: "val={{ $value }}", value: floatPtr(0.00012345), want: "val=0.0001234"},
		{name: "whitespace tolerance", tmpl: "{{   $labels.hostname   }}/{{$labels. if_name}}={{$value}}", labels: labels, value: floatPtr(12), want: "core-01/ether1=12"},
		{name: "missing label expands empty", tmpl: "iface=[{{ $labels.missing }}]", labels: labels, want: "iface=[]"},
		{name: "nil labels map expands empty", tmpl: "h=[{{ $labels.hostname }}]", labels: nil, want: "h=[]"},
		{name: "unknown expression preserved", tmpl: "x={{ $unknown }}", labels: labels, want: "x={{ $unknown }}"},
		{name: "unclosed expression preserved", tmpl: "x={{ $labels.hostname", labels: labels, want: "x={{ $labels.hostname"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderTemplate(tc.tmpl, tc.labels, tc.value)
			if got != tc.want {
				t.Fatalf("RenderTemplate(%q) = %q, want %q", tc.tmpl, got, tc.want)
			}
		})
	}
}

// --- 2. Metric evaluation tests ---

func TestEvaluateCondition_OperatorsHysteresisAndNonFinite(t *testing.T) {
	tests := []struct {
		name   string
		cond   domain.AlertCondition
		val    float64
		firing bool
		want   bool
	}{
		{name: "present always true", cond: domain.AlertCondition{Operator: domain.AlertConditionOpPresent}, val: -999, want: true},
		{name: "empty operator defaults to present", cond: domain.AlertCondition{}, val: 0, want: true},
		{name: "gt false on equal", cond: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: floatPtr(80)}, val: 80, want: false},
		{name: "gt true above", cond: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: floatPtr(80)}, val: 80.1, want: true},
		{name: "gte true on equal", cond: domain.AlertCondition{Operator: domain.AlertConditionOpGTE, Threshold: floatPtr(80)}, val: 80, want: true},
		{name: "gte false below", cond: domain.AlertCondition{Operator: domain.AlertConditionOpGTE, Threshold: floatPtr(80)}, val: 79.9, want: false},
		{name: "lt true below", cond: domain.AlertCondition{Operator: domain.AlertConditionOpLT, Threshold: floatPtr(10)}, val: 9.9, want: true},
		{name: "lt false equal", cond: domain.AlertCondition{Operator: domain.AlertConditionOpLT, Threshold: floatPtr(10)}, val: 10, want: false},
		{name: "lte true equal", cond: domain.AlertCondition{Operator: domain.AlertConditionOpLTE, Threshold: floatPtr(10)}, val: 10, want: true},
		{name: "eq true", cond: domain.AlertCondition{Operator: domain.AlertConditionOpEQ, Threshold: floatPtr(0)}, val: 0, want: true},
		{name: "eq false", cond: domain.AlertCondition{Operator: domain.AlertConditionOpEQ, Threshold: floatPtr(0)}, val: 1, want: false},
		{name: "neq true", cond: domain.AlertCondition{Operator: domain.AlertConditionOpNEQ, Threshold: floatPtr(1)}, val: 2, want: true},
		{name: "neq false", cond: domain.AlertCondition{Operator: domain.AlertConditionOpNEQ, Threshold: floatPtr(1)}, val: 1, want: false},
		// Hysteresis tests
		{name: "gt hysteresis holds inside band", cond: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: floatPtr(85), ResolveThreshold: floatPtr(75)}, val: 80, firing: true, want: true},
		{name: "gt hysteresis resolves at resolve threshold", cond: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: floatPtr(85), ResolveThreshold: floatPtr(75)}, val: 75, firing: true, want: false},
		{name: "gt hysteresis does not fire inside band when ok", cond: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: floatPtr(85), ResolveThreshold: floatPtr(75)}, val: 80, firing: false, want: false},
		{name: "lt hysteresis holds inside band", cond: domain.AlertCondition{Operator: domain.AlertConditionOpLT, Threshold: floatPtr(20), ResolveThreshold: floatPtr(30)}, val: 25, firing: true, want: true},
		{name: "lt hysteresis resolves at resolve threshold", cond: domain.AlertCondition{Operator: domain.AlertConditionOpLT, Threshold: floatPtr(20), ResolveThreshold: floatPtr(30)}, val: 30, firing: true, want: false},
		// Non-finite
		{name: "NaN ignored even for present", cond: domain.AlertCondition{Operator: domain.AlertConditionOpPresent}, val: math.NaN(), want: false},
		{name: "+Inf ignored", cond: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: floatPtr(0)}, val: math.Inf(1), want: false},
		{name: "-Inf ignored", cond: domain.AlertCondition{Operator: domain.AlertConditionOpLT, Threshold: floatPtr(0)}, val: math.Inf(-1), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := EvaluateCondition(tc.cond, tc.val, tc.firing); got != tc.want {
				t.Fatalf("EvaluateCondition() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEvaluateMetricRule_FiltersNaNInfAndResolvesDeviceUUIDAndIP(t *testing.T) {
	devByID := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	devByIP := uuid.MustParse("22222222-2222-2222-2222-222222222222")

	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{Metric: map[string]string{"device_id": devByID.String()}, Value: monitoringquery.SamplePoint{Value: floatPtr(91)}},
					{Metric: map[string]string{"ip": "10.0.0.2"}, Value: monitoringquery.SamplePoint{Value: floatPtr(88)}},
					{Metric: map[string]string{"hostname": "nan-box"}, Value: monitoringquery.SamplePoint{Value: floatPtr(math.NaN())}},
					{Metric: map[string]string{"hostname": "inf-box"}, Value: monitoringquery.SamplePoint{Value: floatPtr(math.Inf(1))}},
					{Metric: map[string]string{"hostname": "nil-box"}, Value: monitoringquery.SamplePoint{Value: nil}},
				},
			}, nil
		},
	}
	lookup := &fakeDeviceLookup{
		byID: map[uuid.UUID]domain.Device{
			devByID: {ID: devByID, Hostname: "uuid-router"},
		},
		byIP: map[string]cache.DeviceIPMatch{
			"10.0.0.2": {DeviceID: devByIP, Hostname: "ip-router"},
		},
	}

	rule := baseMetricRule("r-cpu", domain.AlertConditionOpGT, 85)
	cands, err := evaluateMetricRule(context.Background(), qs, lookup, rule, nil, time.Now().UTC(), 5*time.Second)
	if err != nil {
		t.Fatalf("evaluateMetricRule: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("expected 2 valid candidates (NaN/Inf/nil ignored), got %d", len(cands))
	}
	if cands[0].DeviceID == nil || *cands[0].DeviceID != devByID.String() || cands[0].Hostname != "uuid-router" {
		t.Fatalf("unexpected UUID-resolved candidate: %+v", cands[0])
	}
	if cands[1].DeviceID == nil || *cands[1].DeviceID != devByIP.String() || cands[1].Hostname != "ip-router" {
		t.Fatalf("unexpected IP-resolved candidate: %+v", cands[1])
	}
}

func TestEvaluator_UpstreamQueryErrorRecordsErrorAndNeverAutoResolves(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	devID := uuid.MustParse("11111111-1111-1111-1111-111111111111")

	repo := newFakeAlertRepo()
	rule := baseMetricRule("r-err", domain.AlertConditionOpGT, 85)
	repo.rules = []domain.AlertRule{rule}

	var shouldFail atomic.Bool
	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			if shouldFail.Load() {
				return nil, errors.New("victoriametrics HTTP 503")
			}
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{Metric: map[string]string{"device_id": devID.String(), "hostname": "core-01"}, Value: monitoringquery.SamplePoint{Value: floatPtr(95)}},
				},
			}, nil
		},
	}
	notif := &fakeNotifier{}
	sink := &fakePipelineSink{}

	ev := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: qs,
		Notifier:     notif,
		PipelineSink: sink,
		Now:          func() time.Time { return now },
	})

	// Tick 1: incident fires.
	ev.EvaluateOnce(context.Background())
	alerts, _ := sink.latest()
	if len(alerts[devID]) != 1 {
		t.Fatalf("expected firing alert pushed to pipeline, got %+v", alerts)
	}

	// Tick 2: upstream query fails -> records last_eval_error, incident MUST stay firing.
	now = now.Add(30 * time.Second)
	shouldFail.Store(true)
	ev.EvaluateOnce(context.Background())

	repo.mu.Lock()
	lastErr := repo.evalStatusErr["r-err"]
	activeCount := 0
	for _, inst := range repo.instances {
		if inst.State == domain.AlertInstanceStateFiring {
			activeCount++
		}
	}
	repo.mu.Unlock()

	if !strings.Contains(lastErr, "503") {
		t.Fatalf("expected last_eval_error containing 503, got %q", lastErr)
	}
	if activeCount != 1 {
		t.Fatalf("expected firing incident preserved on upstream error, got activeCount=%d", activeCount)
	}
	for _, n := range notif.snapshot() {
		if n.eventType == "resolved" {
			t.Fatal("upstream query error must never emit a resolved notification")
		}
	}
}

// --- 3. Log evaluation tests ---

func TestEvaluateLogRule_FiltersAllowSystemLogsAndGrouping(t *testing.T) {
	devA := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	devB := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)

	makeEntries := func() *monitoringquery.RawLogsQueryResult {
		return &monitoringquery.RawLogsQueryResult{
			Entries: []monitoringquery.NormalizedLogEntry{
				{DeviceID: devA.String(), Hostname: "rtr-a", Topic: "bgp", Severity: "error"},
				{DeviceID: devA.String(), Hostname: "rtr-a", Topic: "bgp", Severity: "error"},
				{DeviceID: devB.String(), Hostname: "rtr-b", Topic: "ospf", Severity: "error"},
			},
			Count: 3,
		}
	}

	t.Run("AllowSystemLogs strictly gated by monitoring:system:read and structured filter composed", func(t *testing.T) {
		cases := []struct {
			name      string
			perm      string
			srcType   string
			wantAllow bool
			wantSub   string
		}{
			{name: "system perm allows theia_backend", perm: domain.PermissionMonitoringSystemRead, srcType: "theia_backend", wantAllow: true, wantSub: `source_type:="theia_backend"`},
			{name: "empty perm blocks theia_backend and downgrades to syslog", perm: "", srcType: "theia_backend", wantAllow: false, wantSub: `source_type:="syslog"`},
			{name: "logs:read perm does not allow system logs", perm: domain.PermissionLogsRead, srcType: "all", wantAllow: false, wantSub: `source_type:="syslog"`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				qs := &fakeQueryService{
					logsFn: func(context.Context, monitoringquery.RawLogsQueryRequest) (*monitoringquery.RawLogsQueryResult, error) {
						return makeEntries(), nil
					},
				}
				rule := domain.AlertRule{
					ID:                 "log-perm",
					Kind:               domain.AlertRuleKindLog,
					QueryExpr:          "flap",
					RequiredPermission: tc.perm,
					Condition: domain.AlertCondition{
						Operator:         domain.AlertConditionOpGTE,
						Threshold:        floatPtr(1),
						LogWindowSeconds: 120,
						LogSourceType:    tc.srcType,
						LogSeverities:    []string{"error"},
						LogTopics:        []string{"bgp"},
						LogPattern:       "session down",
						LogDeviceID:      devA.String(),
					},
				}
				_, err := evaluateLogRule(context.Background(), qs, nil, rule, nil, now, 10*time.Second)
				if err != nil {
					t.Fatalf("evaluateLogRule: %v", err)
				}
				req := qs.lastLogReq()
				if req.AllowSystemLogs != tc.wantAllow {
					t.Fatalf("AllowSystemLogs = %v, want %v", req.AllowSystemLogs, tc.wantAllow)
				}
				if !strings.Contains(req.Query, tc.wantSub) || !strings.Contains(req.Query, "flap") || !strings.Contains(req.Query, "bgp") {
					t.Fatalf("unexpected composed LogsQL query: %q", req.Query)
				}
			})
		}
	})

	t.Run("GroupBy device_id produces per-device counts vs fleet-wide count", func(t *testing.T) {
		qs := &fakeQueryService{
			logsFn: func(context.Context, monitoringquery.RawLogsQueryRequest) (*monitoringquery.RawLogsQueryResult, error) {
				return makeEntries(), nil
			},
		}
		groupedRule := domain.AlertRule{
			ID:        "log-grouped",
			Kind:      domain.AlertRuleKindLog,
			QueryExpr: "bgp",
			Condition: domain.AlertCondition{
				Operator:  domain.AlertConditionOpGTE,
				Threshold: floatPtr(2),
				GroupBy:   "device_id",
			},
		}
		cands, err := evaluateLogRule(context.Background(), qs, nil, groupedRule, nil, now, 5*time.Second)
		if err != nil {
			t.Fatalf("grouped evaluateLogRule: %v", err)
		}
		if len(cands) != 2 {
			t.Fatalf("expected 2 device buckets, got %d", len(cands))
		}
		breaching := 0
		for _, c := range cands {
			if c.DeviceID != nil && *c.DeviceID == devA.String() && *c.Value != 2 {
				t.Fatalf("expected count=2 for devA, got %v", *c.Value)
			}
			if c.DeviceID != nil && *c.DeviceID == devB.String() && *c.Value != 1 {
				t.Fatalf("expected count=1 for devB, got %v", *c.Value)
			}
			if c.Breaching {
				breaching++
			}
		}
		if breaching != 1 {
			t.Fatalf("expected only devA breaching, got %d", breaching)
		}

		fleetRule := groupedRule
		fleetRule.Condition.GroupBy = ""
		fleetRule.Condition.Threshold = floatPtr(3)
		fleetCands, err := evaluateLogRule(context.Background(), qs, nil, fleetRule, nil, now, 5*time.Second)
		if err != nil {
			t.Fatalf("fleet evaluateLogRule: %v", err)
		}
		if len(fleetCands) != 1 || *fleetCands[0].Value != 3 || !fleetCands[0].Breaching {
			t.Fatalf("unexpected fleet-wide candidate: %+v", fleetCands)
		}
	})
}

// --- 4. State machine tests ---

func TestEvaluator_StateMachineFullLifecycleHysteresisRepeatAndNotifyOnResolve(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	devID := uuid.MustParse("11111111-1111-1111-1111-111111111111")

	repo := newFakeAlertRepo()
	rule := baseMetricRule("r-sm", domain.AlertConditionOpGT, 85)
	rule.Condition.ResolveThreshold = floatPtr(75)
	rule.ForSeconds = 60
	rule.ResolveForSeconds = 30
	rule.RepeatIntervalSeconds = 120
	rule.NotifyOnResolve = true
	repo.rules = []domain.AlertRule{rule}

	var curVal atomic.Int64
	curVal.Store(90)
	var returnSeries atomic.Bool
	returnSeries.Store(true)

	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			if !returnSeries.Load() {
				return &monitoringquery.InstantQueryResult{}, nil
			}
			v := float64(curVal.Load())
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{Metric: map[string]string{"device_id": devID.String(), "hostname": "rtr-1"}, Value: monitoringquery.SamplePoint{Value: &v}},
				},
			}, nil
		},
	}
	notif := &fakeNotifier{}
	sink := &fakePipelineSink{}
	wsHub := &fakeBroadcaster{}

	ev := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: qs,
		Notifier:     notif,
		PipelineSink: sink,
		Broadcaster:  wsHub,
		Now:          func() time.Time { return now },
	})

	// t=0: ok -> pending (must NOT notify or push to pipeline).
	ev.EvaluateOnce(context.Background())
	if len(notif.snapshot()) != 0 {
		t.Fatal("pending alert must not send notification")
	}
	if alerts, _ := sink.latest(); len(alerts) != 0 {
		t.Fatalf("pending alert must not be pushed to pipeline, got %+v", alerts)
	}

	// t=30s: still pending (< for_seconds=60).
	now = now.Add(30 * time.Second)
	ev.EvaluateOnce(context.Background())
	if len(notif.snapshot()) != 0 {
		t.Fatal("alert must remain pending before for_seconds elapses")
	}

	// t=60s: pending -> firing (notifies once, pushes to pipeline).
	now = now.Add(30 * time.Second)
	ev.EvaluateOnce(context.Background())
	if len(notif.snapshot()) != 1 || notif.snapshot()[0].eventType != "firing" {
		t.Fatalf("expected 1 firing notification, got %+v", notif.snapshot())
	}
	if alerts, _ := sink.latest(); len(alerts[devID]) != 1 {
		t.Fatalf("expected firing alert in pipeline, got %+v", alerts)
	}

	// t=90s: value drops to 80 (inside hysteresis band 75..85) -> MUST keep firing!
	now = now.Add(30 * time.Second)
	curVal.Store(80)
	ev.EvaluateOnce(context.Background())
	if alerts, _ := sink.latest(); len(alerts[devID]) != 1 {
		t.Fatal("hysteresis should keep alert firing at 80 inside [75, 85]")
	}

	// t=150s: 90s since last notify (< repeat_interval=120) -> no repeat notify yet.
	now = now.Add(60 * time.Second)
	ev.EvaluateOnce(context.Background())
	if len(notif.snapshot()) != 1 {
		t.Fatalf("should not repeat-notify before repeat_interval_seconds, got %d", len(notif.snapshot()))
	}

	// t=180s: 120s since last notify -> repeat notify fires.
	now = now.Add(30 * time.Second)
	ev.EvaluateOnce(context.Background())
	if len(notif.snapshot()) != 2 || notif.snapshot()[1].eventType != "firing" {
		t.Fatalf("expected repeat firing notification, got %+v", notif.snapshot())
	}

	// t=200s: value drops to 70 (past resolve_threshold) -> held by resolve_for_seconds=30.
	now = now.Add(20 * time.Second)
	curVal.Store(70)
	ev.EvaluateOnce(context.Background())
	if len(notif.snapshot()) != 2 {
		t.Fatal("resolve_for_seconds must delay resolution")
	}

	// t=230s: resolve_for_seconds elapsed -> resolves and notifies "resolved".
	now = now.Add(30 * time.Second)
	ev.EvaluateOnce(context.Background())
	snaps := notif.snapshot()
	if len(snaps) != 3 || snaps[2].eventType != "resolved" {
		t.Fatalf("expected resolved notification, got %+v", snaps)
	}
	if alerts, _ := sink.latest(); len(alerts) != 0 {
		t.Fatalf("expected pipeline cleared after resolve, got %+v", alerts)
	}
}

func TestEvaluator_TransientPendingDeletedWithZeroResolvedNotification(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	repo := newFakeAlertRepo()
	rule := baseMetricRule("r-transient", domain.AlertConditionOpGT, 85)
	rule.ForSeconds = 120
	repo.rules = []domain.AlertRule{rule}

	var breaching atomic.Bool
	breaching.Store(true)
	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			if !breaching.Load() {
				return &monitoringquery.InstantQueryResult{}, nil
			}
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{Metric: map[string]string{"hostname": "flap-01"}, Value: monitoringquery.SamplePoint{Value: floatPtr(95)}},
				},
			}, nil
		},
	}
	notif := &fakeNotifier{}
	ev := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: qs,
		Notifier:     notif,
		Now:          func() time.Time { return now },
	})

	ev.EvaluateOnce(context.Background())
	now = now.Add(30 * time.Second)
	breaching.Store(false)
	ev.EvaluateOnce(context.Background())

	_, deletes, history, _ := repo.writeCounts()
	if deletes != 1 {
		t.Fatalf("expected DeleteAlertInstance called once for transient pending, got %d", deletes)
	}
	if history != 0 {
		t.Fatalf("expected zero history events for transient pending, got %d", history)
	}
	if len(notif.snapshot()) != 0 {
		t.Fatalf("expected zero notifications for transient pending, got %+v", notif.snapshot())
	}
}

func TestEvaluator_NotifyOnResolveOffAndDisabledRuleClearsActive(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	devID := uuid.MustParse("11111111-1111-1111-1111-111111111111")

	repo := newFakeAlertRepo()
	rule := baseMetricRule("r-no-resolve", domain.AlertConditionOpGT, 80)
	rule.NotifyOnResolve = false
	repo.rules = []domain.AlertRule{rule}

	var breaching atomic.Bool
	breaching.Store(true)
	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			if !breaching.Load() {
				return &monitoringquery.InstantQueryResult{}, nil
			}
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{Metric: map[string]string{"device_id": devID.String(), "hostname": "core-1"}, Value: monitoringquery.SamplePoint{Value: floatPtr(90)}},
				},
			}, nil
		},
	}
	notif := &fakeNotifier{}
	sink := &fakePipelineSink{}

	ev := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: qs,
		Notifier:     notif,
		PipelineSink: sink,
		Now:          func() time.Time { return now },
	})

	// Fire -> resolve with NotifyOnResolve=false.
	ev.EvaluateOnce(context.Background())
	breaching.Store(false)
	now = now.Add(30 * time.Second)
	ev.EvaluateOnce(context.Background())
	if snaps := notif.snapshot(); len(snaps) != 1 || snaps[0].eventType != "firing" {
		t.Fatalf("expected no resolved notification when notify_on_resolve=false, got %+v", snaps)
	}

	// Re-fire then disable the rule -> active firing instance cleared + history reason=rule_disabled.
	breaching.Store(true)
	now = now.Add(30 * time.Second)
	ev.EvaluateOnce(context.Background())
	if alerts, _ := sink.latest(); len(alerts[devID]) != 1 {
		t.Fatal("expected alert re-firing before disable")
	}

	repo.mu.Lock()
	repo.rules[0].Enabled = false
	repo.mu.Unlock()
	now = now.Add(30 * time.Second)
	ev.EvaluateOnce(context.Background())

	if alerts, _ := sink.latest(); len(alerts) != 0 {
		t.Fatalf("disabling rule must clear pipeline alerts, got %+v", alerts)
	}
	foundDisabledHistory := false
	for _, h := range repo.historyEvents() {
		if h.EventType == domain.AlertHistoryEventResolved && h.Details["reason"] == "rule_disabled" {
			foundDisabledHistory = true
		}
	}
	if !foundDisabledHistory {
		t.Fatal("expected resolved history event with reason=rule_disabled")
	}
}

// --- 5. Silences tests ---

func TestMatchSilences_WindowBoundsAndANDSemantics(t *testing.T) {
	base := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	rule := baseMetricRule("r-1", domain.AlertConditionOpGT, 80)
	cand := AlertEvaluationCandidate{
		DeviceID: strPtr("dev-1"),
		Labels:   map[string]string{"env": "prod", "if_name": "ether1-uplink", "role": "core"},
	}
	areaIDs := []string{"area-north"}

	fullSilence := domain.AlertSilence{
		ID:       "sil-all",
		RuleID:   strPtr("r-1"),
		DeviceID: strPtr("dev-1"),
		AreaID:   strPtr("area-north"),
		Matchers: []domain.AlertLabelMatcher{
			{Name: "env", Operator: domain.AlertMatcherOpEQ, Value: "prod"},
			{Name: "role", Operator: domain.AlertMatcherOpNEQ, Value: "lab"},
			{Name: "if_name", Operator: domain.AlertMatcherOpRegex, Value: `^ether1-.*`},
			{Name: "if_name", Operator: domain.AlertMatcherOpNotRegex, Value: `pppoe`},
		},
		StartsAt: base,
		EndsAt:   base.Add(time.Hour),
	}

	// Window bounds: [starts_at, ends_at) and expired_at == nil.
	if ok, _ := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{fullSilence}, base.Add(-time.Second)); ok {
		t.Fatal("silence must be inactive before starts_at")
	}
	if ok, ids := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{fullSilence}, base); !ok || len(ids) != 1 || ids[0] != "sil-all" {
		t.Fatalf("silence must match at starts_at, got ok=%v ids=%v", ok, ids)
	}
	if ok, _ := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{fullSilence}, base.Add(time.Hour)); ok {
		t.Fatal("silence must be inactive at ends_at")
	}
	expired := fullSilence
	expired.ExpiredAt = timePtr(base.Add(10 * time.Minute))
	if ok, _ := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{expired}, base.Add(20*time.Minute)); ok {
		t.Fatal("expired silence must never match")
	}

	// AND semantics: changing any single predicate prevents match.
	wrongRule := fullSilence
	wrongRule.RuleID = strPtr("r-other")
	if ok, _ := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{wrongRule}, base); ok {
		t.Fatal("mismatched rule_id must not match")
	}
	wrongDevice := fullSilence
	wrongDevice.DeviceID = strPtr("dev-other")
	if ok, _ := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{wrongDevice}, base); ok {
		t.Fatal("mismatched device_id must not match")
	}
	wrongArea := fullSilence
	wrongArea.AreaID = strPtr("area-south")
	if ok, _ := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{wrongArea}, base); ok {
		t.Fatal("mismatched area_id must not match")
	}
	wrongMatcher := fullSilence
	wrongMatcher.Matchers = append([]domain.AlertLabelMatcher(nil), fullSilence.Matchers...)
	wrongMatcher.Matchers[2] = domain.AlertLabelMatcher{Name: "if_name", Operator: domain.AlertMatcherOpRegex, Value: `^sfp-`}
	if ok, _ := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{wrongMatcher}, base); ok {
		t.Fatal("mismatched regex matcher must not match")
	}

	// Defensive guard: empty-scope silence never suppresses.
	empty := domain.AlertSilence{ID: "sil-empty", StartsAt: base, EndsAt: base.Add(time.Hour)}
	if ok, _ := MatchSilences(rule, cand, areaIDs, []domain.AlertSilence{empty}, base); ok {
		t.Fatal("empty-scope silence must never suppress alerts")
	}
}

func TestEvaluator_SilencedAlertSuppressesNotificationsAndEmitsSilencedHistory(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	devID := uuid.MustParse("11111111-1111-1111-1111-111111111111")

	repo := newFakeAlertRepo()
	repo.rules = []domain.AlertRule{baseMetricRule("r-sil", domain.AlertConditionOpGT, 80)}
	repo.silences = []domain.AlertSilence{
		{
			ID:       "sil-1",
			RuleID:   strPtr("r-sil"),
			DeviceID: strPtr(devID.String()),
			StartsAt: now.Add(-time.Minute),
			EndsAt:   now.Add(time.Hour),
		},
	}

	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{Metric: map[string]string{"device_id": devID.String(), "hostname": "rtr-sil"}, Value: monitoringquery.SamplePoint{Value: floatPtr(99)}},
				},
			}, nil
		},
	}
	notif := &fakeNotifier{}
	ev := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: qs,
		Notifier:     notif,
		Now:          func() time.Time { return now },
	})

	ev.EvaluateOnce(context.Background())

	if len(notif.snapshot()) != 0 {
		t.Fatalf("silenced alert must suppress notifications, got %+v", notif.snapshot())
	}
	foundSilencedHist := false
	for _, h := range repo.historyEvents() {
		if h.EventType == domain.AlertHistoryEventSilenced {
			foundSilencedHist = true
		}
	}
	if !foundSilencedHist {
		t.Fatal("expected AlertHistoryEventSilenced in history")
	}
	repo.mu.Lock()
	for _, inst := range repo.instances {
		if !inst.Silenced || len(inst.SilenceIDs) != 1 || inst.SilenceIDs[0] != "sil-1" {
			t.Fatalf("expected instance marked silenced with [sil-1], got %+v", inst)
		}
	}
	repo.mu.Unlock()
}

// --- 6. Pipeline unification tests ---

func TestEvaluator_SetNativeAlertsOnlyFiringValidDeviceUUID(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	validDev := uuid.MustParse("11111111-1111-1111-1111-111111111111")

	repo := newFakeAlertRepo()
	firingRule := baseMetricRule("r-firing", domain.AlertConditionOpGT, 80)
	pendingRule := baseMetricRule("r-pending", domain.AlertConditionOpGT, 80)
	pendingRule.ForSeconds = 300
	repo.rules = []domain.AlertRule{firingRule, pendingRule}

	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{Metric: map[string]string{"device_id": validDev.String(), "hostname": "good-dev"}, Value: monitoringquery.SamplePoint{Value: floatPtr(95)}},
					{Metric: map[string]string{"device_id": uuid.Nil.String(), "hostname": "nil-uuid"}, Value: monitoringquery.SamplePoint{Value: floatPtr(95)}},
					{Metric: map[string]string{"hostname": "fleet-wide"}, Value: monitoringquery.SamplePoint{Value: floatPtr(95)}},
				},
			}, nil
		},
	}
	sink := &fakePipelineSink{}

	ev := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: qs,
		PipelineSink: sink,
		Now:          func() time.Time { return now },
	})

	ev.EvaluateOnce(context.Background())

	alerts, calls := sink.latest()
	if calls == 0 {
		t.Fatal("expected SetNativeAlerts to be called")
	}
	if len(alerts) != 1 {
		t.Fatalf("expected exactly 1 device in pipeline alerts, got %+v", alerts)
	}
	if _, hasNil := alerts[uuid.Nil]; hasNil {
		t.Fatal("SetNativeAlerts must NEVER include uuid.Nil")
	}
	if len(alerts[validDev]) != 1 || alerts[validDev][0].State != string(domain.AlertInstanceStateFiring) {
		t.Fatalf("expected only firing alert for validDev (never pending), got %+v", alerts[validDev])
	}
}

// --- 7. DryRunRule tests ---

func TestEvaluator_DryRunRuleMetricAndLogZeroSideEffects(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	repo := newFakeAlertRepo()
	notif := &fakeNotifier{}
	sink := &fakePipelineSink{}
	wsHub := &fakeBroadcaster{}

	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{Metric: map[string]string{"hostname": "hot-rtr"}, Value: monitoringquery.SamplePoint{Value: floatPtr(92)}},
					{Metric: map[string]string{"hostname": "cool-rtr"}, Value: monitoringquery.SamplePoint{Value: floatPtr(40)}},
				},
			}, nil
		},
		logsFn: func(context.Context, monitoringquery.RawLogsQueryRequest) (*monitoringquery.RawLogsQueryResult, error) {
			return &monitoringquery.RawLogsQueryResult{
				Entries: []monitoringquery.NormalizedLogEntry{
					{DeviceID: "dev-1", Hostname: "log-rtr", Message: "bgp down"},
					{DeviceID: "dev-1", Hostname: "log-rtr", Message: "bgp down"},
				},
				Count: 2,
			}, nil
		},
	}

	ev := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: qs,
		Notifier:     notif,
		PipelineSink: sink,
		Broadcaster:  wsHub,
		Now:          func() time.Time { return now },
	})

	metricRes, err := ev.DryRunRule(context.Background(), baseMetricRule("dry-m", domain.AlertConditionOpGT, 85))
	if err != nil {
		t.Fatalf("DryRunRule metric: %v", err)
	}
	if !metricRes.OK || !metricRes.WouldFire || metricRes.TotalSeries != 2 || metricRes.MatchingCount != 1 {
		t.Fatalf("unexpected metric dry-run result: %+v", metricRes)
	}
	if metricRes.Samples[0].Summary != "CPU high on hot-rtr (92)" {
		t.Fatalf("unexpected rendered summary: %q", metricRes.Samples[0].Summary)
	}

	logRule := domain.AlertRule{
		ID:        "dry-l",
		Name:      "BGPFlap",
		Kind:      domain.AlertRuleKindLog,
		QueryExpr: "bgp",
		Condition: domain.AlertCondition{Operator: domain.AlertConditionOpGTE, Threshold: floatPtr(2), GroupBy: "device_id"},
		Annotations: map[string]string{
			"summary": "BGP flaps on {{ $labels.hostname }}: {{ $value }}",
		},
	}
	logRes, err := ev.DryRunRule(context.Background(), logRule)
	if err != nil {
		t.Fatalf("DryRunRule log: %v", err)
	}
	if !logRes.OK || !logRes.WouldFire || logRes.MatchingCount != 1 || logRes.Samples[0].Summary != "BGP flaps on log-rtr: 2" {
		t.Fatalf("unexpected log dry-run result: %+v", logRes)
	}

	upserts, deletes, history, evalWrites := repo.writeCounts()
	if upserts != 0 || deletes != 0 || history != 0 || evalWrites != 0 {
		t.Fatalf("DryRunRule must perform zero DB writes, got upserts=%d deletes=%d history=%d eval=%d", upserts, deletes, history, evalWrites)
	}
	if len(notif.snapshot()) != 0 {
		t.Fatal("DryRunRule must enqueue zero notifications")
	}
	if len(wsHub.events()) != 0 {
		t.Fatal("DryRunRule must emit zero WS broadcasts")
	}
	if _, sinkCalls := sink.latest(); sinkCalls != 0 {
		t.Fatal("DryRunRule must never call SetNativeAlerts")
	}
}

// --- 8. HistoryPruner tests ---

type fakePruneRepo struct {
	mu             sync.Mutex
	historyCutoffs []time.Time
	instCutoffs    []time.Time
	historyDeleted int64
	instDeleted    int64
	histErr        error
	instErr        error
	pruneCh        chan time.Time
}

func (f *fakePruneRepo) PruneAlertHistory(_ context.Context, cutoff time.Time) (int64, error) {
	f.mu.Lock()
	f.historyCutoffs = append(f.historyCutoffs, cutoff)
	del, err := f.historyDeleted, f.histErr
	ch := f.pruneCh
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- cutoff:
		default:
		}
	}
	return del, err
}

func (f *fakePruneRepo) DeleteStaleResolvedAlertInstances(_ context.Context, cutoff time.Time) (int64, error) {
	f.mu.Lock()
	f.instCutoffs = append(f.instCutoffs, cutoff)
	del, err := f.instDeleted, f.instErr
	f.mu.Unlock()
	return del, err
}

func TestHistoryPruner_RetentionCutoffDefault90AndCleanStop(t *testing.T) {
	fixedNow := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)

	repo := &fakePruneRepo{
		historyDeleted: 14,
		instDeleted:    3,
	}
	pruner := NewHistoryPruner(HistoryPrunerConfig{
		Repo:          repo,
		RetentionDays: 0, // must default to 90 days
		Now:           func() time.Time { return fixedNow },
	})

	res, err := pruner.PruneOnce(context.Background())
	if err != nil {
		t.Fatalf("PruneOnce: %v", err)
	}
	wantCutoff := fixedNow.AddDate(0, 0, -90)
	if !res.Cutoff.Equal(wantCutoff) {
		t.Fatalf("cutoff = %s, want %s", res.Cutoff, wantCutoff)
	}
	if res.HistoryDeleted != 14 || res.InstancesDeleted != 3 {
		t.Fatalf("unexpected prune result: %+v", res)
	}

	// Partial errors joined cleanly.
	errRepo := &fakePruneRepo{histErr: errors.New("hist boom"), instErr: errors.New("inst boom")}
	errPruner := NewHistoryPruner(HistoryPrunerConfig{Repo: errRepo, RetentionDays: 30, Now: func() time.Time { return fixedNow }})
	_, err = errPruner.PruneOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "hist boom") || !strings.Contains(err.Error(), "inst boom") {
		t.Fatalf("expected joined prune errors, got %v", err)
	}

	// Lifecycle: Start runs prune pass and Stop exits cleanly (and is idempotent).
	bgRepo := &fakePruneRepo{pruneCh: make(chan time.Time, 1)}
	bgPruner := NewHistoryPruner(HistoryPrunerConfig{
		Repo:            bgRepo,
		RetentionDays:   90,
		InitialDelay:    5 * time.Millisecond,
		Interval:        50 * time.Millisecond,
		ShutdownTimeout: time.Second,
		Now:             func() time.Time { return fixedNow },
	})
	bgPruner.Start()
	bgPruner.Start() // idempotent

	select {
	case gotCutoff := <-bgRepo.pruneCh:
		if !gotCutoff.Equal(wantCutoff) {
			t.Fatalf("background cutoff = %s, want %s", gotCutoff, wantCutoff)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for background HistoryPruner pass")
	}

	bgPruner.Stop()
	bgPruner.Stop() // idempotent

	// Stop before Start is safe.
	unstarted := NewHistoryPruner(HistoryPrunerConfig{})
	unstarted.Stop()
}

func TestEvaluator_StopMidTickNoSemaphoreDeadlock(t *testing.T) {
	const totalRules = 12
	repo := newFakeAlertRepo()
	for i := 0; i < totalRules; i++ {
		id := uuid.NewString()
		repo.rules = append(repo.rules, domain.AlertRule{
			ID:                  id,
			UID:                 "slow-rule-" + id[:8],
			Name:                "Slow Rule",
			Kind:                domain.AlertRuleKindMetric,
			QueryExpr:           "up",
			Condition:           domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: floatPtr(0)},
			EvalIntervalSeconds: 60,
			Severity:            domain.AlertSeverityWarning,
			Enabled:             true,
		})
	}

	var inFlight atomic.Int32
	saturated := make(chan struct{})
	var saturatedOnce sync.Once

	querySvc := &fakeQueryService{
		instantFn: func(ctx context.Context, _ monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			if inFlight.Add(1) >= DefaultMaxConcurrency {
				saturatedOnce.Do(func() { close(saturated) })
			}
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}

	eval := NewEvaluator(EvaluatorConfig{
		Repo:            repo,
		QueryService:    querySvc,
		EvalInterval:    time.Hour,
		RuleTimeout:     5 * time.Second,
		MaxConcurrency:  DefaultMaxConcurrency,
		ShutdownTimeout: 3 * time.Second,
	})

	eval.Start()
	select {
	case <-saturated:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for semaphore saturation")
	}

	stopStart := time.Now()
	eval.Stop()
	if elapsed := time.Since(stopStart); elapsed > time.Second {
		t.Fatalf("Evaluator.Stop() took %s, expected prompt exit without semaphore deadlock", elapsed)
	}
}

func TestEvaluator_TriggerImmediateSyncBypassesLastEvaluated(t *testing.T) {
	repo := newFakeAlertRepo()
	repo.rules = []domain.AlertRule{
		{
			ID:                  "rule-long-interval",
			UID:                 "rule-long-interval",
			Name:                "Long Interval Rule",
			Kind:                domain.AlertRuleKindMetric,
			QueryExpr:           "up",
			Condition:           domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: floatPtr(0)},
			EvalIntervalSeconds: 3600,
			Severity:            domain.AlertSeverityWarning,
			Enabled:             true,
		},
	}

	var evalCount atomic.Int32
	evalCh := make(chan int32, 4)
	querySvc := &fakeQueryService{
		instantFn: func(_ context.Context, _ monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			n := evalCount.Add(1)
			select {
			case evalCh <- n:
			default:
			}
			return &monitoringquery.InstantQueryResult{}, nil
		},
	}

	fixedNow := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	eval := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: querySvc,
		EvalInterval: time.Hour,
		Now:          func() time.Time { return fixedNow },
	})
	eval.Start()
	t.Cleanup(eval.Stop)

	select {
	case n := <-evalCh:
		if n != 1 {
			t.Fatalf("initial eval count = %d, want 1", n)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for initial evaluation")
	}

	// Trigger immediate sync without advancing clock; must bypass 3600s lastEvaluated guard.
	eval.TriggerImmediateSync()
	select {
	case n := <-evalCh:
		if n != 2 {
			t.Fatalf("triggered eval count = %d, want 2", n)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for TriggerImmediateSync to force re-evaluation")
	}
}

func TestLogGroupedFingerprintStableAcrossVolatileSecondaryLabels(t *testing.T) {
	rule := domain.AlertRule{
		ID:        "rule-log-multihomed",
		Name:      "Auth Failures",
		Kind:      domain.AlertRuleKindLog,
		Labels:    map[string]string{"env": "prod"},
		Condition: domain.AlertCondition{Operator: domain.AlertConditionOpGTE, Threshold: floatPtr(1), GroupBy: "device_id"},
	}

	res1 := &monitoringquery.RawLogsQueryResult{
		Count: 1,
		Entries: []monitoringquery.NormalizedLogEntry{
			{DeviceID: "dev-1", Hostname: "core-rtr-01", Vendor: "mikrotik", SourceIP: "10.0.0.1"},
		},
	}
	res2 := &monitoringquery.RawLogsQueryResult{
		Count: 1,
		Entries: []monitoringquery.NormalizedLogEntry{
			{DeviceID: "dev-1", Hostname: "core-rtr-01", Vendor: "cisco", SourceIP: "10.0.0.2"},
		},
	}

	c1 := buildLogCandidates(rule, res1, nil, nil)
	c2 := buildLogCandidates(rule, res2, nil, nil)
	if len(c1) != 1 || len(c2) != 1 {
		t.Fatalf("expected 1 candidate each, got %d and %d", len(c1), len(c2))
	}
	if c1[0].Fingerprint != c2[0].Fingerprint {
		t.Fatalf("fingerprint changed across volatile source_ip/vendor: %s != %s", c1[0].Fingerprint, c2[0].Fingerprint)
	}
	if c1[0].Labels["source_ip"] != "10.0.0.1" || c2[0].Labels["source_ip"] != "10.0.0.2" {
		t.Fatalf("expected secondary labels preserved for templates, got %v and %v", c1[0].Labels, c2[0].Labels)
	}
}

func TestCompileSilences_PrecompilesRegexMatchers(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	silences := []domain.AlertSilence{
		{
			ID:       "sil-regex",
			StartsAt: now.Add(-time.Minute),
			EndsAt:   now.Add(time.Hour),
			Matchers: []domain.AlertLabelMatcher{
				{Name: "hostname", Operator: domain.AlertMatcherOpRegex, Value: "^core-rtr-\\d+$"},
				{Name: "env", Operator: domain.AlertMatcherOpNotRegex, Value: "^dev$"},
			},
		},
		{
			ID:       "sil-bad-regex",
			StartsAt: now.Add(-time.Minute),
			EndsAt:   now.Add(time.Hour),
			Matchers: []domain.AlertLabelMatcher{
				{Name: "hostname", Operator: domain.AlertMatcherOpRegex, Value: "[unclosed"},
			},
		},
	}

	compiled := CompileSilences(silences)
	matched, ids := MatchCompiledSilences(
		domain.AlertRule{ID: "r-1"},
		AlertEvaluationCandidate{Labels: map[string]string{"hostname": "core-rtr-01", "env": "prod"}},
		nil,
		compiled,
		now,
	)
	if !matched || len(ids) != 1 || ids[0] != "sil-regex" {
		t.Fatalf("MatchCompiledSilences = (%v, %v), want (true, [sil-regex])", matched, ids)
	}
}

func TestEvaluator_DeferredHydrationSyncsUnchangedFiringAlertsToPipeline(t *testing.T) {
	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	devID := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	rule := baseMetricRule("r-static", domain.AlertConditionOpGT, 80)
	rule.Annotations = map[string]string{"summary": "Device down on {{ $labels.hostname }}"}

	labels := map[string]string{"device_id": devID.String(), "hostname": "edge-rtr-01"}
	fp := ComputeFingerprint(rule.ID, labels)
	firingSince := now.Add(-10 * time.Minute)

	repo := newFakeAlertRepo()
	repo.rules = []domain.AlertRule{rule}
	repo.instances[instMapKey(rule.ID, fp)] = domain.AlertInstance{
		ID:          "inst-preexisting",
		RuleID:      rule.ID,
		RuleUID:     rule.UID,
		RuleName:    rule.Name,
		Kind:        rule.Kind,
		Fingerprint: fp,
		State:       domain.AlertInstanceStateFiring,
		Severity:    rule.Severity,
		DeviceID:    strPtr(devID.String()),
		Hostname:    "edge-rtr-01",
		Labels:      labels,
		Summary:     "Device down on edge-rtr-01",
		FiringSince: &firingSince,
		LastEvalAt:  firingSince,
	}
	// Simulate transient DB failure during initial startup hydration.
	repo.listInstancesErr = errors.New("db starting up")

	qs := &fakeQueryService{
		instantFn: func(context.Context, monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
			return &monitoringquery.InstantQueryResult{
				Series: []monitoringquery.InstantSeries{
					{
						Metric: map[string]string{"device_id": devID.String(), "hostname": "edge-rtr-01"},
						Value:  monitoringquery.SamplePoint{Value: floatPtr(95)},
					},
				},
			}, nil
		},
	}
	sink := &fakePipelineSink{}

	ev := NewEvaluator(EvaluatorConfig{
		Repo:         repo,
		QueryService: qs,
		PipelineSink: sink,
		Now:          func() time.Time { return now },
	})

	// Initial hydration fails -> returns false and leaves pipeline empty.
	if ev.hydrateActiveInstances(context.Background()) {
		t.Fatal("expected initial hydrateActiveInstances to return false on DB error")
	}
	ev.syncPipelineAlerts()
	if alerts, _ := sink.latest(); len(alerts) != 0 {
		t.Fatalf("expected empty pipeline alerts after failed startup hydration, got %+v", alerts)
	}

	// DB recovers; EvaluateOnce retries hydration and re-evaluates the unchanged firing alert.
	repo.mu.Lock()
	repo.listInstancesErr = nil
	repo.mu.Unlock()

	ev.EvaluateOnce(context.Background())

	alerts, calls := sink.latest()
	if calls < 2 {
		t.Fatalf("expected deferred hydration to trigger syncPipelineAlerts, got %d calls", calls)
	}
	if len(alerts[devID]) != 1 || alerts[devID][0].State != string(domain.AlertInstanceStateFiring) {
		t.Fatalf("expected pre-existing firing alert synced to pipeline after deferred hydration, got %+v", alerts)
	}
}
