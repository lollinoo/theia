/**
 * Exercises canvas diagnostics topology canvas behavior so refactors preserve the documented contract.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  clearCanvasDiagnosticEvents,
  exportCanvasDiagnostics,
  getCanvasDiagnosticsSnapshot,
  incrementCanvasDiagnosticCount,
  recordCanvasDiagnosticEvent,
  resetCanvasDiagnostics,
  subscribeCanvasDiagnostics,
  updateCanvasDiagnosticsState,
} from './canvasDiagnostics';
import {
  clearCanvasMetrics,
  recordCanvasComponentRenderMetric,
  recordCanvasMetric,
  setCanvasRenderMetricsEnabled,
} from './canvasInstrumentation';

describe('canvasDiagnostics', () => {
  beforeEach(() => {
    clearCanvasMetrics();
    resetCanvasDiagnostics();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('returns a safe initial snapshot', () => {
    const snapshot = getCanvasDiagnosticsSnapshot();

    expect(snapshot).toMatchObject({
      topology: { lastTopologyLoadStatus: 'idle' },
      websocket: {
        connected: false,
        reconnectCount: 0,
        resyncRequiredCount: 0,
        topologyChangedCount: 0,
        runtimeRecoveryPhase: 'idle',
        runtimeRecoveryCount: 0,
        runtimeReplayRecoveryCount: 0,
        runtimeSnapshotRecoveryCount: 0,
        runtimeHttpFallbackCount: 0,
        runtimeRecoveryFailureCount: 0,
      },
      graph: {
        canonicalNodeCount: 0,
        canonicalEdgeCount: 0,
        displayedNodeCount: 0,
        displayedEdgeCount: 0,
        ghostNodeCount: 0,
        selectedNodeCount: 0,
        selectedEdgeCount: 0,
      },
      layout: { pendingLayout: false },
      positions: {
        pendingSaveCount: 0,
        lastSaveStatus: 'idle',
      },
      manualEdgeMigration: {
        status: 'idle',
        pendingCount: 0,
        appliedCount: 0,
        failedCount: 0,
        skippedCount: 0,
        attemptCount: 0,
      },
    });
    expect(() => JSON.stringify(snapshot)).not.toThrow();
  });

  it('saturates diagnostic counters at the largest safe integer', () => {
    expect(incrementCanvasDiagnosticCount(0)).toBe(1);
    expect(incrementCanvasDiagnosticCount(Number.MAX_SAFE_INTEGER - 1)).toBe(
      Number.MAX_SAFE_INTEGER,
    );
    expect(incrementCanvasDiagnosticCount(Number.MAX_SAFE_INTEGER)).toBe(Number.MAX_SAFE_INTEGER);
    expect(incrementCanvasDiagnosticCount(Number.POSITIVE_INFINITY)).toBe(1);
  });

  it('retains runtime recovery cursor and aggregate diagnostics', () => {
    updateCanvasDiagnosticsState({
      websocket: {
        runtimeStreamId: 'runtime-stream-9',
        runtimeRecoveryPhase: 'http-fallback',
        runtimeRecoveryTargetVersion: '12',
        lastRuntimeRecoveryMode: 'http-fallback',
        lastRuntimeRecoveryDurationMs: 5_000,
        lastRuntimeAckVersion: '11',
        runtimeRecoveryCount: 3,
        runtimeReplayRecoveryCount: 1,
        runtimeSnapshotRecoveryCount: 1,
        runtimeHttpFallbackCount: 1,
        runtimeRecoveryFailureCount: 0,
      },
    });

    expect(getCanvasDiagnosticsSnapshot().websocket).toMatchObject({
      runtimeStreamId: 'runtime-stream-9',
      runtimeRecoveryPhase: 'http-fallback',
      runtimeRecoveryTargetVersion: '12',
      lastRuntimeRecoveryMode: 'http-fallback',
      lastRuntimeRecoveryDurationMs: 5_000,
      lastRuntimeAckVersion: '11',
      runtimeRecoveryCount: 3,
      runtimeReplayRecoveryCount: 1,
      runtimeSnapshotRecoveryCount: 1,
      runtimeHttpFallbackCount: 1,
      runtimeRecoveryFailureCount: 0,
    });
  });

  it('merges partial state updates without dropping previous fields', () => {
    updateCanvasDiagnosticsState({
      topology: {
        topologyVersion: 'topo-1',
        lastTopologyLoadStatus: 'loading',
      },
    });
    updateCanvasDiagnosticsState({
      topology: {
        lastTopologyLoadStatus: 'success',
        lastTopologyLoadReason: 'topology_changed',
      },
    });

    expect(getCanvasDiagnosticsSnapshot().topology).toMatchObject({
      topologyVersion: 'topo-1',
      lastTopologyLoadStatus: 'success',
      lastTopologyLoadReason: 'topology_changed',
    });
  });

  it('merges partial manual edge migration updates without dropping previous fields', () => {
    updateCanvasDiagnosticsState({
      manualEdgeMigration: {
        status: 'failed',
        attemptCount: 2,
        pendingCount: 1,
        failedCount: 1,
        lastAttemptAt: '2026-05-05T00:00:00.000Z',
        lastError: 'backend unavailable',
      },
    });
    updateCanvasDiagnosticsState({
      manualEdgeMigration: {
        status: 'retried',
        pendingCount: 0,
        skippedCount: 1,
      },
    });

    expect(getCanvasDiagnosticsSnapshot().manualEdgeMigration).toMatchObject({
      status: 'retried',
      attemptCount: 2,
      pendingCount: 0,
      failedCount: 1,
      skippedCount: 1,
      lastAttemptAt: '2026-05-05T00:00:00.000Z',
      lastError: 'backend unavailable',
    });
  });

  it('keeps only the newest 200 diagnostic events', () => {
    for (let index = 0; index < 205; index += 1) {
      recordCanvasDiagnosticEvent({
        level: 'info',
        source: 'topology',
        event: 'topology.load.succeeded',
        message: `load ${index}`,
      });
    }

    const exported = exportCanvasDiagnostics();

    expect(exported.events).toHaveLength(200);
    expect(exported.events[0]).toMatchObject({ message: 'load 5' });
  });

  it('notifies subscribers asynchronously and coalesces rapid diagnostics updates', () => {
    vi.useFakeTimers();
    const listener = vi.fn();
    const unsubscribe = subscribeCanvasDiagnostics(listener);

    updateCanvasDiagnosticsState({
      websocket: {
        connected: true,
      },
    });
    recordCanvasDiagnosticEvent({
      level: 'debug',
      source: 'runtime',
      event: 'runtime.delta.applied',
      message: 'Runtime delta applied',
    });

    expect(listener).not.toHaveBeenCalled();

    vi.runOnlyPendingTimers();

    expect(listener).toHaveBeenCalledTimes(1);
    unsubscribe();
  });

  it('assigns unique ids to diagnostic events recorded in the same millisecond', () => {
    const timestamp = '2026-05-01T22:20:59.399Z';

    recordCanvasDiagnosticEvent({
      timestamp,
      level: 'debug',
      source: 'runtime',
      event: 'runtime.delta.applied',
      message: 'first delta',
    });
    recordCanvasDiagnosticEvent({
      timestamp,
      level: 'debug',
      source: 'runtime',
      event: 'runtime.delta.applied',
      message: 'second delta',
    });

    const ids = exportCanvasDiagnostics().events.map((event) => event.id);

    expect(new Set(ids).size).toBe(ids.length);
  });

  it('clears events independently of diagnostics state', () => {
    updateCanvasDiagnosticsState({
      graph: {
        canonicalNodeCount: 3,
      },
    });
    recordCanvasDiagnosticEvent({
      level: 'warn',
      source: 'runtime',
      event: 'runtime.delta.rejected',
      message: 'delta rejected',
    });

    clearCanvasDiagnosticEvents();

    const exported = exportCanvasDiagnostics();
    expect(exported.events).toEqual([]);
    expect(exported.diagnostics.graph.canonicalNodeCount).toBe(3);
  });

  it('includes aggregated canvas metrics and window helpers in the export', () => {
    recordCanvasMetric({
      name: 'composeCanvasTopology',
      scenario: 'runtime',
      durationMs: 12,
      timestamp: 1,
    });

    const exported = window.__THEIA_CANVAS_DIAGNOSTICS_EXPORT__?.();

    expect(exported).toMatchObject({
      version: 1,
      metrics: {
        'runtime:composeCanvasTopology': {
          count: 1,
          minMs: 12,
          maxMs: 12,
          avgMs: 12,
          p95Ms: 12,
        },
      },
    });
    expect(window.__THEIA_CANVAS_DIAGNOSTICS__?.().performance.metrics).toMatchObject({
      'runtime:composeCanvasTopology': expect.objectContaining({ count: 1 }),
    });
    expect(() => JSON.stringify(exported)).not.toThrow();
  });

  it('includes aggregate component render metrics in diagnostics exports', () => {
    setCanvasRenderMetricsEnabled(true);
    recordCanvasComponentRenderMetric('DeviceCard', 12, { deviceId: 'dev-1' });

    expect(exportCanvasDiagnostics().metrics).toMatchObject({
      'runtime:deviceCardRender': expect.objectContaining({ count: 1 }),
    });
    expect(getCanvasDiagnosticsSnapshot().performance.metrics).toMatchObject({
      'runtime:deviceCardRender': expect.objectContaining({ count: 1 }),
    });
  });

  it('sanitizes flat primitive, nested, and circular diagnostic metadata safely', () => {
    const nested = { count: 2 };
    const circular: Record<string, unknown> = {};
    circular.self = circular;

    recordCanvasDiagnosticEvent({
      level: 'debug',
      source: 'topology',
      event: 'metadata.flat',
      message: 'flat',
      metadata: { count: 3, ok: true, label: 'map-1', missing: undefined, invalid: Number.NaN },
    });
    recordCanvasDiagnosticEvent({
      level: 'debug',
      source: 'topology',
      event: 'metadata.nested',
      message: 'nested',
      metadata: { nested },
    });
    nested.count = 99;
    recordCanvasDiagnosticEvent({
      level: 'warn',
      source: 'topology',
      event: 'metadata.circular',
      message: 'circular',
      metadata: circular,
    });

    const events = exportCanvasDiagnostics().events;
    expect(events[0]?.metadata).toEqual({
      count: 3,
      ok: true,
      label: 'map-1',
      invalid: null,
    });
    expect(events[1]?.metadata).toEqual({ nested: { count: 2 } });
    expect(events[2]?.metadata).toEqual({ serialization_error: true });
  });
});
