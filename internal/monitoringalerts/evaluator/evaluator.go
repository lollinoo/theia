package evaluator

// This file implements the native Go alert Evaluator loop with bounded rule concurrency,
// startup DB hydration, disabled/deleted rule cleanup, dry-run testing, pipeline alert
// synchronization, and graceful Stop() lifecycle.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/cache"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/logging"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/ws"
)

const (
	// DefaultEvalInterval is the default base tick interval for the evaluator loop.
	DefaultEvalInterval = 15 * time.Second
	// DefaultRuleTimeout caps individual rule query execution.
	DefaultRuleTimeout = 15 * time.Second
	// DefaultMaxConcurrency caps parallel rule evaluations per tick.
	DefaultMaxConcurrency = 8
	// DefaultShutdownTimeout bounds graceful shutdown drain below runtimeChildStopTimeout.
	DefaultShutdownTimeout = 4 * time.Second
)

// QueryService is the narrow query contract satisfied directly by *monitoringquery.Service.
type QueryService interface {
	InstantQuery(ctx context.Context, req monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error)
	QueryRawLogs(ctx context.Context, req monitoringquery.RawLogsQueryRequest) (*monitoringquery.RawLogsQueryResult, error)
}

// DeviceLookup resolves device identity and area memberships without coupling to cache internals.
// *cache.DeviceLinkCache satisfies this interface directly.
type DeviceLookup interface {
	LookupDeviceByIP(ip string) (cache.DeviceIPMatch, bool)
	GetDeviceByID(id uuid.UUID) (domain.Device, bool, error)
}

// NotificationEnqueuer decouples the evaluator from the notifier package so runtime
// bootstrap can bridge them without creating a compile-time dependency cycle.
type NotificationEnqueuer interface {
	EnqueueAlertNotification(rule domain.AlertRule, inst domain.AlertInstance, eventType string, channelIDs []string)
}

// NativeAlertSink pushes firing device-scoped alerts into the realtime pipeline.
// *worker.PipelineOrchestrator satisfies this interface directly.
type NativeAlertSink interface {
	SetNativeAlerts(alertsByDevice map[uuid.UUID][]domain.AlertState)
}

// EventBroadcaster broadcasts additive WebSocket alert event signals.
// *ws.Hub satisfies this interface directly.
type EventBroadcaster interface {
	Broadcast(msg ws.Message)
}

// DryRunSample is one evaluated candidate series returned by DryRunRule.
type DryRunSample struct {
	Fingerprint string            `json:"fingerprint"`
	Labels      map[string]string `json:"labels"`
	Value       *float64          `json:"value,omitempty"`
	Breaching   bool              `json:"breaching"`
	Summary     string            `json:"summary"`
	Description string            `json:"description,omitempty"`
	DeviceID    *string           `json:"device_id,omitempty"`
	Hostname    string            `json:"hostname,omitempty"`
}

// DryRunResult is the pure read-only output of DryRunRule.
type DryRunResult struct {
	OK            bool           `json:"ok"`
	RuleID        string         `json:"rule_id,omitempty"`
	WouldFire     bool           `json:"would_fire"`
	TotalSeries   int            `json:"total_series"`
	MatchingCount int            `json:"matching_count"`
	DurationMS    int64          `json:"duration_ms"`
	Samples       []DryRunSample `json:"samples"`
	Error         string         `json:"error,omitempty"`
}

// EvaluatorConfig configures the native alert Evaluator.
type EvaluatorConfig struct {
	Repo            domain.MonitoringAlertingRepository
	QueryService    QueryService
	DeviceLookup    DeviceLookup
	Notifier        NotificationEnqueuer
	PipelineSink    NativeAlertSink
	Broadcaster     EventBroadcaster
	EvalInterval    time.Duration
	RuleTimeout     time.Duration
	MaxConcurrency  int
	ShutdownTimeout time.Duration
	Now             func() time.Time
}

// Evaluator periodically evaluates enabled metric and log alert rules, maintains
// instance state machines, dispatches notifications, and synchronizes firing alerts
// to the pipeline.
type Evaluator struct {
	repo            domain.MonitoringAlertingRepository
	querySvc        QueryService
	deviceLookup    DeviceLookup
	notifier        NotificationEnqueuer
	pipelineSink    NativeAlertSink
	broadcaster     EventBroadcaster
	evalInterval    time.Duration
	ruleTimeout     time.Duration
	maxConcurrency  int
	shutdownTimeout time.Duration
	now             func() time.Time

	mu                  sync.Mutex
	activeInstances     map[instanceKey]domain.AlertInstance
	resolvePendingSince map[instanceKey]time.Time
	lastEvaluated       map[string]time.Time
	hydrated            bool

	triggerCh chan struct{}

	lifecycleMu sync.Mutex
	started     bool
	stopped     bool
	runCtx      context.Context
	runCancel   context.CancelFunc
	doneCh      chan struct{}
	stopOnce    sync.Once
}

// NewEvaluator constructs an Evaluator with safe defaults for omitted durations/limits.
func NewEvaluator(cfg EvaluatorConfig) *Evaluator {
	evalInterval := cfg.EvalInterval
	if evalInterval <= 0 {
		evalInterval = DefaultEvalInterval
	}
	ruleTimeout := cfg.RuleTimeout
	if ruleTimeout <= 0 {
		ruleTimeout = DefaultRuleTimeout
	}
	maxConc := cfg.MaxConcurrency
	if maxConc <= 0 {
		maxConc = DefaultMaxConcurrency
	}
	shutdownTimeout := cfg.ShutdownTimeout
	if shutdownTimeout <= 0 || shutdownTimeout > DefaultShutdownTimeout {
		shutdownTimeout = DefaultShutdownTimeout
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Evaluator{
		repo:                cfg.Repo,
		querySvc:            cfg.QueryService,
		deviceLookup:        cfg.DeviceLookup,
		notifier:            cfg.Notifier,
		pipelineSink:        cfg.PipelineSink,
		broadcaster:         cfg.Broadcaster,
		evalInterval:        evalInterval,
		ruleTimeout:         ruleTimeout,
		maxConcurrency:      maxConc,
		shutdownTimeout:     shutdownTimeout,
		now:                 nowFn,
		activeInstances:     make(map[instanceKey]domain.AlertInstance),
		resolvePendingSince: make(map[instanceKey]time.Time),
		lastEvaluated:       make(map[string]time.Time),
		triggerCh:           make(chan struct{}, 1),
	}
}

// Start launches the background evaluation loop using an internal context so
// Stop() controls draining cleanly regardless of root context cancellation.
func (e *Evaluator) Start() {
	if e == nil {
		return
	}
	e.lifecycleMu.Lock()
	if e.started || e.stopped {
		e.lifecycleMu.Unlock()
		return
	}
	e.runCtx, e.runCancel = context.WithCancel(context.Background())
	e.doneCh = make(chan struct{})
	e.started = true
	e.lifecycleMu.Unlock()

	go e.loop()
}

// Stop signals the evaluation loop to exit and waits up to ShutdownTimeout (<=4s)
// for any active tick to drain cleanly. Safe to call multiple times or before Start().
func (e *Evaluator) Stop() {
	if e == nil {
		return
	}
	e.stopOnce.Do(func() {
		e.lifecycleMu.Lock()
		e.stopped = true
		started := e.started
		cancel := e.runCancel
		doneCh := e.doneCh
		e.lifecycleMu.Unlock()

		if !started {
			return
		}
		if cancel != nil {
			cancel()
		}
		if doneCh == nil {
			return
		}

		timer := time.NewTimer(e.shutdownTimeout)
		defer timer.Stop()
		select {
		case <-doneCh:
		case <-timer.C:
			logging.Warnf("evaluator: shutdown drain timed out after %s", e.shutdownTimeout)
		}
	})
}

// TriggerImmediateSync wakes the evaluator loop to run a tick immediately
// (for example after rules or silences are mutated via the REST API).
func (e *Evaluator) TriggerImmediateSync() {
	if e == nil {
		return
	}
	select {
	case e.triggerCh <- struct{}{}:
	default:
	}
}

func (e *Evaluator) loop() {
	defer close(e.doneCh)

	e.hydrateActiveInstances(e.runCtx)
	e.syncPipelineAlerts()
	e.EvaluateOnce(e.runCtx)

	ticker := time.NewTicker(e.evalInterval)
	defer ticker.Stop()

	for {
		select {
		case <-e.runCtx.Done():
			return
		case <-ticker.C:
			e.evaluateOnce(e.runCtx, false)
		case <-e.triggerCh:
			e.evaluateOnce(e.runCtx, true)
		}
	}
}

func (e *Evaluator) hydrateActiveInstances(ctx context.Context) bool {
	if e.repo == nil {
		return false
	}
	e.mu.Lock()
	if e.hydrated {
		e.mu.Unlock()
		return false
	}
	e.mu.Unlock()

	hydrateCtx, cancel := context.WithTimeout(ctx, e.ruleTimeout)
	defer cancel()

	instances, err := e.repo.ListAlertInstances(hydrateCtx, domain.AlertInstanceListFilter{
		States: []domain.AlertInstanceState{
			domain.AlertInstanceStatePending,
			domain.AlertInstanceStateFiring,
		},
	})
	if err != nil {
		logging.Warnf("evaluator: failed to hydrate active alert instances from DB: %v", err)
		return false
	}

	e.mu.Lock()
	for _, inst := range instances {
		key := instanceKey{ruleID: inst.RuleID, fingerprint: inst.Fingerprint}
		e.activeInstances[key] = cloneAlertInstance(inst)
	}
	e.hydrated = true
	e.mu.Unlock()
	return len(instances) > 0
}

// EvaluateOnce executes a single evaluation pass across all due enabled rules,
// cleans up instances for disabled/deleted rules, and syncs firing device alerts.
func (e *Evaluator) EvaluateOnce(ctx context.Context) {
	e.evaluateOnce(ctx, false)
}

func (e *Evaluator) evaluateOnce(ctx context.Context, forceAll bool) {
	if e == nil || e.repo == nil || ctx.Err() != nil {
		return
	}

	// Retry startup hydration if the initial DB load failed transiently.
	hydrated := e.hydrateActiveInstances(ctx)

	now := e.now().UTC()

	rules, err := e.repo.ListAlertRules(ctx, domain.AlertRuleListFilter{})
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			logging.Warnf("evaluator: failed to list alert rules: %v", err)
		}
		if hydrated {
			e.syncPipelineAlerts()
		}
		return
	}

	var compiledSilences []CompiledSilence
	silences, err := e.repo.ListActiveAlertSilences(ctx, now)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			logging.Warnf("evaluator: failed to list active alert silences: %v", err)
		}
	} else if len(silences) > 0 {
		// Precompile silence matcher regexes once per evaluation pass.
		compiledSilences = CompileSilences(silences)
	}

	allRulesByID := make(map[string]domain.AlertRule, len(rules))
	enabledRulesByID := make(map[string]domain.AlertRule, len(rules))
	dueRules := make([]domain.AlertRule, 0, len(rules))

	e.mu.Lock()
	for _, rule := range rules {
		allRulesByID[rule.ID] = rule
		if !rule.Enabled {
			delete(e.lastEvaluated, rule.ID)
			continue
		}
		enabledRulesByID[rule.ID] = rule

		interval := time.Duration(rule.EvalIntervalSeconds) * time.Second
		if interval <= 0 {
			interval = time.Duration(domain.AlertRuleDefaultEvalIntervalSeconds) * time.Second
		}
		lastAt, seen := e.lastEvaluated[rule.ID]
		if forceAll || !seen || now.Sub(lastAt) >= interval {
			dueRules = append(dueRules, rule)
		}
	}
	for ruleID := range e.lastEvaluated {
		if _, exists := allRulesByID[ruleID]; !exists {
			delete(e.lastEvaluated, ruleID)
		}
	}
	e.mu.Unlock()

	pipelineDirty := e.cleanupInactiveRuleInstances(ctx, allRulesByID, enabledRulesByID, now) || hydrated

	if len(dueRules) > 0 {
		sem := make(chan struct{}, e.maxConcurrency)
		var wg sync.WaitGroup
		var dirtyMu sync.Mutex

	evalLoop:
		for _, rule := range dueRules {
			if ctx.Err() != nil {
				break evalLoop
			}
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				break evalLoop
			}
			if ctx.Err() != nil {
				<-sem
				break evalLoop
			}

			wg.Add(1)
			go func(r domain.AlertRule) {
				defer wg.Done()
				defer func() { <-sem }()

				changed := e.evaluateSingleRule(ctx, r, compiledSilences, now)
				if changed {
					dirtyMu.Lock()
					pipelineDirty = true
					dirtyMu.Unlock()
				}
			}(rule)
		}
		wg.Wait()
	}

	if pipelineDirty {
		e.syncPipelineAlerts()
	}
}

func (e *Evaluator) evaluateSingleRule(
	ctx context.Context,
	rule domain.AlertRule,
	compiledSilences []CompiledSilence,
	now time.Time,
) bool {
	ruleCtx, cancel := context.WithTimeout(ctx, e.ruleTimeout)
	defer cancel()

	firingFPs := e.firingFingerprintsForRule(rule.ID)

	var (
		candidates []AlertEvaluationCandidate
		evalErr    error
	)
	switch rule.Kind {
	case domain.AlertRuleKindMetric:
		candidates, evalErr = evaluateMetricRule(ruleCtx, e.querySvc, e.deviceLookup, rule, firingFPs, now, e.ruleTimeout)
	case domain.AlertRuleKindLog:
		candidates, evalErr = evaluateLogRule(ruleCtx, e.querySvc, e.deviceLookup, rule, firingFPs, now, e.ruleTimeout)
	default:
		evalErr = fmt.Errorf("unsupported alert rule kind %q", rule.Kind)
	}

	e.mu.Lock()
	e.lastEvaluated[rule.ID] = now
	e.mu.Unlock()

	if evalErr != nil {
		// Never auto-resolve active incidents on transient upstream query errors.
		if !errors.Is(evalErr, context.Canceled) {
			if err := e.repo.UpdateAlertRuleEvalStatus(ctx, rule.ID, now, evalErr.Error()); err != nil {
				logging.Warnf("evaluator: failed to record eval error for rule %s: %v", rule.ID, err)
			}
		}
		return false
	}

	if err := e.repo.UpdateAlertRuleEvalStatus(ctx, rule.ID, now, ""); err != nil && !errors.Is(err, context.Canceled) {
		logging.Warnf("evaluator: failed to update eval status for rule %s: %v", rule.ID, err)
	}

	return e.applyRuleEvaluation(ctx, rule, candidates, compiledSilences, now)
}

func (e *Evaluator) cleanupInactiveRuleInstances(
	ctx context.Context,
	allRulesByID map[string]domain.AlertRule,
	enabledRulesByID map[string]domain.AlertRule,
	now time.Time,
) bool {
	var orphaned []domain.AlertInstance
	e.mu.Lock()
	for k, inst := range e.activeInstances {
		if _, enabled := enabledRulesByID[k.ruleID]; !enabled {
			orphaned = append(orphaned, cloneAlertInstance(inst))
		}
	}
	e.mu.Unlock()

	if len(orphaned) == 0 {
		return false
	}

	pipelineDirty := false
	for _, inst := range orphaned {
		key := instanceKey{ruleID: inst.RuleID, fingerprint: inst.Fingerprint}
		rule, stillExists := allRulesByID[inst.RuleID]

		if !stillExists {
			// Rule was deleted; DB cascade already cleared instances, clean local state.
			e.removeActiveInstance(key)
			if inst.State == domain.AlertInstanceStateFiring && inst.DeviceID != nil {
				pipelineDirty = true
			}
			e.emitAlertEvent("resolved", inst.RuleID, inst.DeviceID, inst.Severity, domain.AlertInstanceStateResolved, now)
			continue
		}

		// Rule exists but is disabled.
		if inst.State == domain.AlertInstanceStatePending {
			if err := e.repo.DeleteAlertInstance(ctx, inst.RuleID, inst.Fingerprint); err != nil {
				logging.Warnf("evaluator: failed to delete pending instance for disabled rule %s: %v", inst.RuleID, err)
			}
			e.removeActiveInstance(key)
			e.emitAlertEvent("resolved", inst.RuleID, inst.DeviceID, inst.Severity, "ok", now)
			continue
		}

		resolvedAt := now
		inst.State = domain.AlertInstanceStateResolved
		inst.ResolvedAt = &resolvedAt
		inst.LastEvalAt = now
		inst.UpdatedAt = now
		saved := e.persistUpsertInstance(ctx, inst)
		e.removeActiveInstance(key)

		e.appendHistory(ctx, rule, saved, domain.AlertHistoryEventResolved, string(domain.AlertInstanceStateFiring), string(domain.AlertInstanceStateResolved), map[string]any{"reason": "rule_disabled"}, now)
		e.emitAlertEvent("resolved", inst.RuleID, saved.DeviceID, saved.Severity, saved.State, now)
		if saved.DeviceID != nil {
			pipelineDirty = true
		}
	}

	return pipelineDirty
}

func (e *Evaluator) firingFingerprintsForRule(ruleID string) map[string]bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out map[string]bool
	for k, inst := range e.activeInstances {
		if k.ruleID == ruleID && inst.State == domain.AlertInstanceStateFiring {
			if out == nil {
				out = make(map[string]bool)
			}
			out[k.fingerprint] = true
		}
	}
	return out
}

// syncPipelineAlerts pushes ONLY firing device-scoped alerts (NEVER pending) to the pipeline sink.
func (e *Evaluator) syncPipelineAlerts() {
	if e.pipelineSink == nil {
		return
	}

	e.mu.Lock()
	alertsByDevice := make(map[uuid.UUID][]domain.AlertState)
	for _, inst := range e.activeInstances {
		if inst.State != domain.AlertInstanceStateFiring || inst.DeviceID == nil {
			continue
		}
		devID, err := uuid.Parse(strings.TrimSpace(*inst.DeviceID))
		if err != nil || devID == uuid.Nil {
			continue
		}
		alertsByDevice[devID] = append(alertsByDevice[devID], domain.AlertState{
			DeviceID:  devID,
			Instance:  inst.Hostname,
			Severity:  string(inst.Severity),
			AlertName: inst.RuleName,
			State:     string(domain.AlertInstanceStateFiring),
			Summary:   inst.Summary,
		})
	}
	e.mu.Unlock()

	e.pipelineSink.SetNativeAlerts(alertsByDevice)
}

// DryRunRule executes a pure read-only evaluation and template rendering for rule
// with zero DB writes, zero notification enqueueing, and zero WS broadcasts.
func (e *Evaluator) DryRunRule(ctx context.Context, rule domain.AlertRule) (DryRunResult, error) {
	started := time.Now()
	now := e.now().UTC()
	if e.querySvc == nil {
		return DryRunResult{
			OK:         false,
			RuleID:     rule.ID,
			DurationMS: time.Since(started).Milliseconds(),
			Samples:    []DryRunSample{},
			Error:      "monitoring query service is not configured",
		}, errors.New("monitoring query service is not configured")
	}

	ruleCtx, cancel := context.WithTimeout(ctx, e.ruleTimeout)
	defer cancel()

	var (
		candidates []AlertEvaluationCandidate
		err        error
	)
	switch rule.Kind {
	case domain.AlertRuleKindMetric:
		candidates, err = evaluateMetricRule(ruleCtx, e.querySvc, e.deviceLookup, rule, nil, now, e.ruleTimeout)
	case domain.AlertRuleKindLog:
		candidates, err = evaluateLogRule(ruleCtx, e.querySvc, e.deviceLookup, rule, nil, now, e.ruleTimeout)
	default:
		err = fmt.Errorf("unsupported alert rule kind %q", rule.Kind)
	}

	durationMS := time.Since(started).Milliseconds()
	if err != nil {
		return DryRunResult{
			OK:         false,
			RuleID:     rule.ID,
			DurationMS: durationMS,
			Samples:    []DryRunSample{},
			Error:      err.Error(),
		}, err
	}

	samples := make([]DryRunSample, 0, len(candidates))
	matchingCount := 0
	for _, cand := range candidates {
		_, summary, description := renderRuleAnnotations(rule, cand.Labels, cand.Value)
		if cand.Breaching {
			matchingCount++
		}
		samples = append(samples, DryRunSample{
			Fingerprint: cand.Fingerprint,
			Labels:      cloneStringMap(cand.Labels),
			Value:       cloneFloatPtr(cand.Value),
			Breaching:   cand.Breaching,
			Summary:     summary,
			Description: description,
			DeviceID:    cloneStringPtr(cand.DeviceID),
			Hostname:    cand.Hostname,
		})
	}

	return DryRunResult{
		OK:            true,
		RuleID:        rule.ID,
		WouldFire:     matchingCount > 0,
		TotalSeries:   len(candidates),
		MatchingCount: matchingCount,
		DurationMS:    durationMS,
		Samples:       samples,
	}, nil
}
