/**
 * Vitest suite for DashboardPanelCard viewport lazy-loading (IntersectionObserver),
 * off-screen auto-refresh pause + catch-up, PanelQueryScheduler bounded concurrency (<= 6),
 * AbortSignal cancellation, Error + Retry recovery, and Explorer handoff buttons.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { DashboardPanel } from '../../../api/monitoringDashboards';
import type { MetricsQueryResponse } from '../../../api/monitoringDatasources';
import { ThemeProvider } from '../../../contexts/ThemeContext';
import { DashboardPanelCard } from './DashboardPanelCard';
import { fetchPanelData, type PanelDataContext } from './panelDataFetcher';
import { MAX_CONCURRENT_PANEL_QUERIES, PanelQueryScheduler } from './panelQueryScheduler';

const mockQueryMonitoringMetrics =
  vi.fn<
    (req: { query: string }, opts?: { signal?: AbortSignal }) => Promise<MetricsQueryResponse>
  >();

vi.mock('../../../api/monitoringDatasources', async () => {
  const actual = await vi.importActual<typeof import('../../../api/monitoringDatasources')>(
    '../../../api/monitoringDatasources',
  );
  return {
    ...actual,
    queryMonitoringMetrics: (req: { query: string }, opts?: { signal?: AbortSignal }) =>
      mockQueryMonitoringMetrics(req, opts),
  };
});

const mockFetchMonitoringLogAggregations = vi.fn();
const mockQueryMonitoringLogs = vi.fn();

vi.mock('../../../api/monitoringLogs', async () => {
  const actual = await vi.importActual<typeof import('../../../api/monitoringLogs')>(
    '../../../api/monitoringLogs',
  );
  return {
    ...actual,
    queryMonitoringLogs: (...args: unknown[]) => mockQueryMonitoringLogs(...args),
    fetchMonitoringLogAggregations: (...args: unknown[]) =>
      mockFetchMonitoringLogAggregations(...args),
  };
});

vi.mock('../charts/echartsCore', () => ({
  echarts: { connect: vi.fn(), disconnect: vi.fn() },
  initChart: () => ({
    group: '',
    setOption: vi.fn(),
    resize: vi.fn(),
    dispose: vi.fn(),
    on: vi.fn(),
    off: vi.fn(),
    dispatchAction: vi.fn(),
    convertFromPixel: vi.fn(() => 0),
    containPixel: vi.fn(() => true),
    getZr: () => ({ on: vi.fn(), off: vi.fn() }),
  }),
  connectChartGroup: vi.fn(),
  disconnectChartGroup: vi.fn(),
  getChartGroupCount: vi.fn(() => 0),
}));

class MockResizeObserver {
  observe = vi.fn();
  unobserve = vi.fn();
  disconnect = vi.fn();
}

interface IOEntry {
  observer: MockIntersectionObserver;
  target: Element;
}

let ioInstances: IOEntry[] = [];

class MockIntersectionObserver {
  private readonly callback: IntersectionObserverCallback;
  constructor(callback: IntersectionObserverCallback) {
    this.callback = callback;
  }
  observe(target: Element) {
    ioInstances.push({ observer: this, target });
  }
  unobserve() {}
  disconnect() {
    ioInstances = ioInstances.filter((entry) => entry.observer !== this);
  }
  trigger(isIntersecting: boolean, target?: Element) {
    const matched = ioInstances.filter(
      (entry) => entry.observer === this && (!target || entry.target === target),
    );
    const entries = matched.map(
      (entry) =>
        ({
          isIntersecting,
          target: entry.target,
          intersectionRatio: isIntersecting ? 1 : 0,
        }) as IntersectionObserverEntry,
    );
    this.callback(entries, this as unknown as IntersectionObserver);
  }
}

function triggerPanelVisibility(panelId: string, isIntersecting: boolean) {
  const card = screen.getByTestId(`dashboard-panel-card-${panelId}`);
  const match = ioInstances.find((entry) => entry.target === card);
  if (!match) {
    throw new Error(`No IntersectionObserver registered for panel "${panelId}"`);
  }
  act(() => {
    match.observer.trigger(isIntersecting, card);
  });
}

function makePanel(id: string, overrides: Partial<DashboardPanel> = {}): DashboardPanel {
  return {
    id,
    type: 'stat',
    title: `Panel ${id}`,
    grid_pos: { x: 0, y: 0, w: 6, h: 4 },
    targets: [
      {
        ref_id: 'A',
        kind: 'metrics',
        expr: `theia_test_metric{panel="${id}"}`,
      },
    ],
    options: { unit: 'dec', decimals: 0 },
    ...overrides,
  };
}

function makeContext(): PanelDataContext {
  return {
    startIso: '2026-12-31T00:00:00.000Z',
    endIso: '2026-12-31T01:00:00.000Z',
    stepSeconds: 15,
    variables: [],
    variableValues: {},
    datasources: [],
  };
}

function makeMetricResponse(value: number): MetricsQueryResponse {
  return {
    datasource_id: 'bundled-vm',
    query_type: 'range',
    result_type: 'matrix',
    series: [
      {
        metric: { __name__: 'theia_test_metric' },
        values: [{ timestampMs: Date.parse('2026-12-31T00:30:00.000Z'), value }],
      },
    ],
    duration_ms: 2,
  };
}

function createDeferred<T>() {
  let resolve!: (val: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe('DashboardPanelCard & PanelQueryScheduler', () => {
  beforeEach(() => {
    ioInstances = [];
    mockQueryMonitoringMetrics.mockReset();
    mockFetchMonitoringLogAggregations.mockReset();
    mockQueryMonitoringLogs.mockReset();
    mockQueryMonitoringLogs.mockResolvedValue({
      entries: [],
      count: 0,
      has_more: false,
      truncated: false,
      duration_ms: 1,
      start: '2026-12-31T00:00:00.000Z',
      end: '2026-12-31T01:00:00.000Z',
    });
    window.localStorage.setItem('theia-theme', 'dark');
    vi.stubGlobal('ResizeObserver', MockResizeObserver);
    vi.stubGlobal('IntersectionObserver', MockIntersectionObserver);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    window.localStorage.clear();
  });

  it('defers queryMonitoringMetrics until IntersectionObserver fires isIntersecting: true', async () => {
    mockQueryMonitoringMetrics.mockResolvedValue(makeMetricResponse(42));
    const scheduler = new PanelQueryScheduler(6);

    render(
      <ThemeProvider>
        <DashboardPanelCard
          panel={makePanel('p-lazy')}
          context={makeContext()}
          scheduler={scheduler}
        />
      </ThemeProvider>,
    );

    expect(screen.getByTestId('panel-skeleton')).toBeInTheDocument();
    expect(mockQueryMonitoringMetrics).not.toHaveBeenCalled();

    triggerPanelVisibility('p-lazy', false);
    expect(mockQueryMonitoringMetrics).not.toHaveBeenCalled();

    triggerPanelVisibility('p-lazy', true);
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(1);
      expect(screen.getByText('42')).toBeInTheDocument();
    });
  });

  it('skips auto-refresh while off-screen and catches up upon re-entering viewport', async () => {
    let callCount = 0;
    mockQueryMonitoringMetrics.mockImplementation(async () => {
      callCount += 1;
      return makeMetricResponse(callCount * 10);
    });
    const scheduler = new PanelQueryScheduler(6);
    const panel = makePanel('p-refresh');
    const context = makeContext();

    const { rerender } = render(
      <ThemeProvider>
        <DashboardPanelCard
          panel={panel}
          context={context}
          refreshGeneration={0}
          scheduler={scheduler}
        />
      </ThemeProvider>,
    );

    triggerPanelVisibility('p-refresh', true);
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(1);
      expect(screen.getByText('10')).toBeInTheDocument();
    });

    // Leave viewport and advance refreshGeneration twice
    triggerPanelVisibility('p-refresh', false);
    rerender(
      <ThemeProvider>
        <DashboardPanelCard
          panel={panel}
          context={context}
          refreshGeneration={1}
          scheduler={scheduler}
        />
      </ThemeProvider>,
    );
    rerender(
      <ThemeProvider>
        <DashboardPanelCard
          panel={panel}
          context={context}
          refreshGeneration={2}
          scheduler={scheduler}
        />
      </ThemeProvider>,
    );

    // Off-screen panel must not trigger queries on auto-refresh ticks
    await act(async () => {
      await Promise.resolve();
    });
    expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(1);

    // Re-entering viewport catches up immediately
    triggerPanelVisibility('p-refresh', true);
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(2);
      expect(screen.getByText('20')).toBeInTheDocument();
    });
  });

  it('PanelQueryScheduler caps concurrency at <= 6 and cancels queued jobs on AbortSignal', async () => {
    const scheduler = new PanelQueryScheduler(MAX_CONCURRENT_PANEL_QUERIES);
    const deferreds = Array.from({ length: 18 }, () => createDeferred<number>());
    let inFlight = 0;
    let peakInFlight = 0;
    const started: number[] = [];

    const controllers = Array.from({ length: 18 }, () => new AbortController());
    const promises = deferreds.map((d, i) =>
      scheduler.schedule(async () => {
        started.push(i);
        inFlight += 1;
        if (inFlight > peakInFlight) peakInFlight = inFlight;
        try {
          return await d.promise;
        } finally {
          inFlight -= 1;
        }
      }, controllers[i].signal),
    );

    // Allow microtasks for the first wave to enter task()
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(MAX_CONCURRENT_PANEL_QUERIES).toBe(6);
    expect(scheduler.activeCount).toBe(6);
    expect(scheduler.pendingCount).toBe(12);
    expect(peakInFlight).toBe(6);

    // Abort two queued tasks (indices 10 and 15) before they ever start
    controllers[10].abort();
    controllers[15].abort();
    await expect(promises[10]).rejects.toMatchObject({ name: 'AbortError' });
    await expect(promises[15]).rejects.toMatchObject({ name: 'AbortError' });
    expect(scheduler.pendingCount).toBe(10);

    // Resolve all deferreds and verify peak never exceeds 6 and aborted jobs never ran
    for (let i = 0; i < deferreds.length; i += 1) {
      deferreds[i].resolve(i);
    }
    for (let i = 0; i < promises.length; i += 1) {
      if (i === 10 || i === 15) continue;
      await expect(promises[i]).resolves.toBe(i);
    }
    expect(peakInFlight).toBeLessThanOrEqual(6);
    expect(started).not.toContain(10);
    expect(started).not.toContain(15);
    expect(scheduler.activeCount).toBe(0);
    expect(scheduler.pendingCount).toBe(0);
  });

  it('caps simultaneous visible DashboardPanelCards at <= 6 in-flight queries', async () => {
    const scheduler = new PanelQueryScheduler(MAX_CONCURRENT_PANEL_QUERIES);
    const deferreds: Array<ReturnType<typeof createDeferred<MetricsQueryResponse>>> = [];
    let inFlight = 0;
    let peakInFlight = 0;

    mockQueryMonitoringMetrics.mockImplementation(() => {
      const deferred = createDeferred<MetricsQueryResponse>();
      deferreds.push(deferred);
      inFlight += 1;
      if (inFlight > peakInFlight) peakInFlight = inFlight;
      return deferred.promise.finally(() => {
        inFlight -= 1;
      });
    });

    const panels = Array.from({ length: 16 }, (_, i) => makePanel(`bulk-${i}`));
    const context = makeContext();

    render(
      <ThemeProvider>
        <div>
          {panels.map((p) => (
            <DashboardPanelCard key={p.id} panel={p} context={context} scheduler={scheduler} />
          ))}
        </div>
      </ThemeProvider>,
    );

    // Make all 16 panels visible simultaneously
    act(() => {
      for (const entry of [...ioInstances]) {
        entry.observer.trigger(true, entry.target);
      }
    });

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(6);
    });
    expect(peakInFlight).toBe(6);
    expect(scheduler.pendingCount).toBe(10);

    // Drain batches until all 16 complete
    while (deferreds.length > 0) {
      const next = deferreds.shift()!;
      await act(async () => {
        next.resolve(makeMetricResponse(1));
        await Promise.resolve();
        await Promise.resolve();
      });
    }

    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(16);
    });
    expect(peakInFlight).toBeLessThanOrEqual(6);
  });

  it('recovers from query errors on Retry and fires Explorer handoff buttons', async () => {
    mockQueryMonitoringMetrics
      .mockRejectedValueOnce(new Error('VictoriaMetrics timeout'))
      .mockResolvedValueOnce(makeMetricResponse(88));

    const onOpenMetricsExplorer = vi.fn();
    const onOpenLogsExplorer = vi.fn();
    const panel = makePanel('p-err');
    const scheduler = new PanelQueryScheduler(6);

    const { unmount } = render(
      <ThemeProvider>
        <DashboardPanelCard
          panel={panel}
          context={makeContext()}
          scheduler={scheduler}
          onOpenMetricsExplorer={onOpenMetricsExplorer}
          onOpenLogsExplorer={onOpenLogsExplorer}
        />
      </ThemeProvider>,
    );

    triggerPanelVisibility('p-err', true);

    await waitFor(() => {
      expect(screen.getByText('Panel query failed')).toBeInTheDocument();
      expect(screen.getByText('VictoriaMetrics timeout')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /Retry/ }));
    await waitFor(() => {
      expect(screen.getByText('88')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /Open in Explorer/ }));
    expect(onOpenMetricsExplorer).toHaveBeenCalledWith(panel);

    fireEvent.click(screen.getByRole('button', { name: /Open Matching Logs/ }));
    expect(onOpenLogsExplorer).toHaveBeenCalledWith(panel);

    unmount();

    // Logs panel hides metrics "Open in Explorer" button
    const logsPanel = makePanel('p-logs', {
      type: 'logs',
      targets: [{ ref_id: 'A', kind: 'logs', log_query: { mode: 'stream' } }],
    });
    render(
      <ThemeProvider>
        <DashboardPanelCard
          panel={logsPanel}
          context={makeContext()}
          scheduler={scheduler}
          onOpenMetricsExplorer={onOpenMetricsExplorer}
          onOpenLogsExplorer={onOpenLogsExplorer}
        />
      </ThemeProvider>,
    );
    expect(screen.queryByRole('button', { name: /Open in Explorer/ })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Open Matching Logs/ })).toBeInTheDocument();
  });

  it('does not refetch on scroll re-entry when unchanged and does not stick Updating on off-screen toggle', async () => {
    const firstDeferred = createDeferred<MetricsQueryResponse>();
    mockQueryMonitoringMetrics.mockReturnValueOnce(firstDeferred.promise);
    const scheduler = new PanelQueryScheduler(6);
    const panel = makePanel('p-scroll');

    render(
      <ThemeProvider>
        <DashboardPanelCard panel={panel} context={makeContext()} scheduler={scheduler} />
      </ThemeProvider>,
    );

    triggerPanelVisibility('p-scroll', true);
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(1);
    });

    // Toggle off-screen while in-flight, then resolve
    triggerPanelVisibility('p-scroll', false);
    await act(async () => {
      firstDeferred.resolve(makeMetricResponse(55));
      await Promise.resolve();
    });

    // Re-enter viewport with no context/refreshGeneration changes -> must NOT refetch or show Updating…
    triggerPanelVisibility('p-scroll', true);
    await waitFor(() => {
      expect(screen.getByText('55')).toBeInTheDocument();
    });
    expect(screen.queryByText('Updating…')).not.toBeInTheDocument();
    expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(1);
  });

  it('renders 0 on log count Stat panels instead of EmptyState and normalizes string topics & raw regex in fetchPanelData', async () => {
    mockFetchMonitoringLogAggregations.mockResolvedValue({
      start: '2026-12-31T00:00:00.000Z',
      end: '2026-12-31T01:00:00.000Z',
      summary: {
        filtered: 0,
        critical_error: 0,
        warning: 0,
        by_severity: { critical: 0, error: 0, warning: 0, info: 0, debug: 0 },
      },
      top_topics: [],
      top_devices: [],
      severities: [],
      facets: { topics: [], vendors: [], severities: [] },
    });

    const logStatPanel = makePanel('p-log-zero', {
      type: 'stat',
      targets: [
        {
          ref_id: 'A',
          kind: 'logs',
          log_query: {
            mode: 'count',
            device_id: '$device_id',
            topics: '$topics',
            severities: ['critical', 'error'],
            search: '$search',
            exclude_regex: '$exclude',
          },
        },
      ],
    });

    const logCtx: PanelDataContext = {
      ...makeContext(),
      variables: [
        { name: 'device_id', type: 'topology', topology_source: 'device', include_all: true },
        { name: 'topics', type: 'custom', multi: true, include_all: true },
        { name: 'search', type: 'textbox' },
        { name: 'exclude', type: 'textbox' },
      ],
      variableValues: {
        device_id: '$__all',
        topics: ['system', 'bgp'],
        search: 'ether1\\d+',
        exclude: 'dhcp\\s+lease',
      },
    };

    await fetchPanelData(logStatPanel, logCtx);
    expect(mockFetchMonitoringLogAggregations).toHaveBeenCalledWith(
      expect.objectContaining({
        topics: ['system', 'bgp'],
        search: 'ether1\\d+',
        exclude_regex: 'dhcp\\s+lease',
      }),
      expect.anything(),
    );
    const firstArg = mockFetchMonitoringLogAggregations.mock.calls[0][0] as Record<string, unknown>;
    expect(firstArg.device_ids).toBeUndefined();

    const scheduler = new PanelQueryScheduler(6);
    render(
      <ThemeProvider>
        <DashboardPanelCard panel={logStatPanel} context={logCtx} scheduler={scheduler} />
      </ThemeProvider>,
    );
    triggerPanelVisibility('p-log-zero', true);

    await waitFor(() => {
      expect(screen.getByText('0')).toBeInTheDocument();
    });
    expect(screen.queryByText('No telemetry data')).not.toBeInTheDocument();
  });

  it('completes fetch under React.StrictMode when IntersectionObserver is undefined without hanging on Skeleton', async () => {
    vi.stubGlobal('IntersectionObserver', undefined);
    mockQueryMonitoringMetrics.mockImplementation(async (_req, opts) => {
      await Promise.resolve();
      if (opts?.signal?.aborted) {
        const err = new Error('Aborted');
        err.name = 'AbortError';
        throw err;
      }
      return makeMetricResponse(77);
    });

    const scheduler = new PanelQueryScheduler(6);

    render(
      <StrictMode>
        <ThemeProvider>
          <DashboardPanelCard
            panel={makePanel('p-strict-no-io')}
            context={makeContext()}
            scheduler={scheduler}
          />
        </ThemeProvider>
      </StrictMode>,
    );

    await waitFor(() => {
      expect(screen.getByText('77')).toBeInTheDocument();
    });
    expect(screen.queryByTestId('panel-skeleton')).not.toBeInTheDocument();
  });

  it('pauses auto-refresh ticks for an off-screen panel whose initial fetch errored until it becomes visible again', async () => {
    mockQueryMonitoringMetrics
      .mockRejectedValueOnce(new Error('Upstream unavailable'))
      .mockResolvedValueOnce(makeMetricResponse(99));

    const scheduler = new PanelQueryScheduler(6);
    const panel = makePanel('p-offscreen-err');
    const context = makeContext();

    const { rerender } = render(
      <ThemeProvider>
        <DashboardPanelCard
          panel={panel}
          context={context}
          refreshGeneration={0}
          scheduler={scheduler}
        />
      </ThemeProvider>,
    );

    triggerPanelVisibility('p-offscreen-err', true);
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(1);
      expect(screen.getByText('Panel query failed')).toBeInTheDocument();
    });

    // Scroll off-screen and advance refreshGeneration twice -> must NOT re-fetch while off-screen
    triggerPanelVisibility('p-offscreen-err', false);
    rerender(
      <ThemeProvider>
        <DashboardPanelCard
          panel={panel}
          context={context}
          refreshGeneration={1}
          scheduler={scheduler}
        />
      </ThemeProvider>,
    );
    rerender(
      <ThemeProvider>
        <DashboardPanelCard
          panel={panel}
          context={context}
          refreshGeneration={2}
          scheduler={scheduler}
        />
      </ThemeProvider>,
    );

    await act(async () => {
      await Promise.resolve();
    });
    expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(1);

    // Re-entering viewport triggers catch-up fetch and recovers
    triggerPanelVisibility('p-offscreen-err', true);
    await waitFor(() => {
      expect(mockQueryMonitoringMetrics).toHaveBeenCalledTimes(2);
      expect(screen.getByText('99')).toBeInTheDocument();
    });
  });
});
