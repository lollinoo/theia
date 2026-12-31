package evaluator

// This file implements the background 90-day alert history and stale resolved
// alert instance pruner with sync.Once-safe graceful shutdown.

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/logging"
)

const (
	// DefaultPrunerInitialDelay delays the first prune pass after startup.
	DefaultPrunerInitialDelay = time.Minute
	// DefaultPrunerInterval is the recurring interval between prune passes.
	DefaultPrunerInterval = 6 * time.Hour
)

// HistoryPruneRepository is the narrow repository contract needed by HistoryPruner.
// domain.MonitoringAlertingRepository satisfies this interface directly.
type HistoryPruneRepository interface {
	PruneAlertHistory(ctx context.Context, cutoff time.Time) (int64, error)
	DeleteStaleResolvedAlertInstances(ctx context.Context, cutoff time.Time) (int64, error)
}

// PruneResult summarizes rows removed in a single prune pass.
type PruneResult struct {
	Cutoff             time.Time
	HistoryDeleted     int64
	InstancesDeleted   int64
}

// HistoryPrunerConfig configures HistoryPruner schedules and retention.
type HistoryPrunerConfig struct {
	Repo            HistoryPruneRepository
	RetentionDays   int
	InitialDelay    time.Duration
	Interval        time.Duration
	ShutdownTimeout time.Duration
	Now             func() time.Time
}

// HistoryPruner periodically deletes alert history and resolved alert instances
// older than RetentionDays.
type HistoryPruner struct {
	repo            HistoryPruneRepository
	retentionDays   int
	initialDelay    time.Duration
	interval        time.Duration
	shutdownTimeout time.Duration
	now             func() time.Time

	lifecycleMu sync.Mutex
	started     bool
	stopped     bool
	runCtx      context.Context
	runCancel   context.CancelFunc
	doneCh      chan struct{}
	stopOnce    sync.Once
}

// NewHistoryPruner constructs a HistoryPruner with safe defaults.
func NewHistoryPruner(cfg HistoryPrunerConfig) *HistoryPruner {
	retentionDays := cfg.RetentionDays
	if retentionDays <= 0 {
		retentionDays = domain.AlertHistoryDefaultRetentionDays
	}
	initialDelay := cfg.InitialDelay
	if initialDelay <= 0 {
		initialDelay = DefaultPrunerInitialDelay
	}
	interval := cfg.Interval
	if interval <= 0 {
		interval = DefaultPrunerInterval
	}
	shutdownTimeout := cfg.ShutdownTimeout
	if shutdownTimeout <= 0 || shutdownTimeout > DefaultShutdownTimeout {
		shutdownTimeout = DefaultShutdownTimeout
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &HistoryPruner{
		repo:            cfg.Repo,
		retentionDays:   retentionDays,
		initialDelay:    initialDelay,
		interval:        interval,
		shutdownTimeout: shutdownTimeout,
		now:             nowFn,
	}
}

// Start launches the background prune loop using an internal context so Stop()
// cleanly terminates waiting or active prune passes.
func (p *HistoryPruner) Start() {
	if p == nil {
		return
	}
	p.lifecycleMu.Lock()
	if p.started || p.stopped {
		p.lifecycleMu.Unlock()
		return
	}
	p.runCtx, p.runCancel = context.WithCancel(context.Background())
	p.doneCh = make(chan struct{})
	p.started = true
	p.lifecycleMu.Unlock()

	go p.loop()
}

// Stop cancels the background prune loop and waits up to ShutdownTimeout (<=4s).
// Safe to call multiple times or before Start().
func (p *HistoryPruner) Stop() {
	if p == nil {
		return
	}
	p.stopOnce.Do(func() {
		p.lifecycleMu.Lock()
		p.stopped = true
		started := p.started
		cancel := p.runCancel
		doneCh := p.doneCh
		p.lifecycleMu.Unlock()

		if !started {
			return
		}
		if cancel != nil {
			cancel()
		}
		if doneCh == nil {
			return
		}

		timer := time.NewTimer(p.shutdownTimeout)
		defer timer.Stop()
		select {
		case <-doneCh:
		case <-timer.C:
			logging.Warnf("alert-history-pruner: shutdown wait timed out after %s", p.shutdownTimeout)
		}
	})
}

func (p *HistoryPruner) loop() {
	defer close(p.doneCh)

	initialTimer := time.NewTimer(p.initialDelay)
	select {
	case <-p.runCtx.Done():
		initialTimer.Stop()
		return
	case <-initialTimer.C:
	}

	_, _ = p.PruneOnce(p.runCtx)

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		select {
		case <-p.runCtx.Done():
			return
		case <-ticker.C:
			_, _ = p.PruneOnce(p.runCtx)
		}
	}
}

// PruneOnce executes one prune pass deleting alert history and resolved alert
// instances older than RetentionDays.
func (p *HistoryPruner) PruneOnce(ctx context.Context) (PruneResult, error) {
	if p == nil || p.repo == nil {
		return PruneResult{}, nil
	}
	if ctx.Err() != nil {
		return PruneResult{}, ctx.Err()
	}

	cutoff := p.now().UTC().AddDate(0, 0, -p.retentionDays)
	result := PruneResult{Cutoff: cutoff}

	historyDeleted, histErr := p.repo.PruneAlertHistory(ctx, cutoff)
	if histErr != nil && !errors.Is(histErr, context.Canceled) {
		logging.Warnf("alert-history-pruner: failed to prune alert history older than %s: %v", cutoff.Format(time.RFC3339), histErr)
	}
	result.HistoryDeleted = historyDeleted

	instancesDeleted, instErr := p.repo.DeleteStaleResolvedAlertInstances(ctx, cutoff)
	if instErr != nil && !errors.Is(instErr, context.Canceled) {
		logging.Warnf("alert-history-pruner: failed to delete stale resolved alert instances older than %s: %v", cutoff.Format(time.RFC3339), instErr)
	}
	result.InstancesDeleted = instancesDeleted

	if historyDeleted > 0 || instancesDeleted > 0 {
		logging.Infof("alert-history-pruner: pruned %d history rows and %d resolved instances older than %s", historyDeleted, instancesDeleted, cutoff.Format(time.RFC3339))
	}

	return result, errors.Join(histErr, instErr)
}
