/**
 * Unit tests for EChartsCanvas wrapper covering mocked ./echartsCore lifecycle,
 * dark/light ThemeProvider option updates, StrictMode double-mount safety, ResizeObserver
 * 0x0 gating, ref-counted crosshair sync groups, ZRender drag-zoom, and datazoom events.
 */
import { act, fireEvent, render, screen } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ThemeProvider, useTheme } from '../../../contexts/ThemeContext';
import { EChartsCanvas } from './EChartsCanvas';
import * as echartsCore from './echartsCore';
import { buildMatteTooltipOption, escapeHtml, readEChartsThemeTokens } from './echartsTheme';

type Handler = (...args: unknown[]) => void;

interface MockZRender {
  handlers: Map<string, Set<Handler>>;
  on: ReturnType<typeof vi.fn>;
  off: ReturnType<typeof vi.fn>;
  emit: (event: string, payload?: unknown) => void;
}

interface MockChartInstance {
  group: string;
  handlers: Map<string, Set<Handler>>;
  zr: MockZRender;
  on: ReturnType<typeof vi.fn>;
  off: ReturnType<typeof vi.fn>;
  setOption: ReturnType<typeof vi.fn>;
  resize: ReturnType<typeof vi.fn>;
  dispose: ReturnType<typeof vi.fn>;
  dispatchAction: ReturnType<typeof vi.fn>;
  containPixel: ReturnType<typeof vi.fn>;
  convertFromPixel: ReturnType<typeof vi.fn>;
  getZr: ReturnType<typeof vi.fn>;
  emit: (event: string, payload?: unknown) => void;
}

const mockCharts: MockChartInstance[] = [];

function createMockChart(): MockChartInstance {
  const handlers = new Map<string, Set<Handler>>();
  const zrHandlers = new Map<string, Set<Handler>>();

  const zr: MockZRender = {
    handlers: zrHandlers,
    on: vi.fn((event: string, fn: Handler) => {
      const set = zrHandlers.get(event) ?? new Set<Handler>();
      set.add(fn);
      zrHandlers.set(event, set);
    }),
    off: vi.fn((event: string, fn: Handler) => {
      zrHandlers.get(event)?.delete(fn);
    }),
    emit: (event: string, payload?: unknown) => {
      for (const fn of zrHandlers.get(event) ?? []) {
        fn(payload);
      }
    },
  };

  const chart: MockChartInstance = {
    group: '',
    handlers,
    zr,
    on: vi.fn((event: string, fn: Handler) => {
      const set = handlers.get(event) ?? new Set<Handler>();
      set.add(fn);
      handlers.set(event, set);
    }),
    off: vi.fn((event: string, fn: Handler) => {
      handlers.get(event)?.delete(fn);
    }),
    setOption: vi.fn(),
    resize: vi.fn(),
    dispose: vi.fn(),
    dispatchAction: vi.fn(),
    containPixel: vi.fn(() => true),
    convertFromPixel: vi.fn((_finder: unknown, px: number) => 1_700_000_000_000 + px * 1000),
    getZr: vi.fn(() => zr),
    emit: (event: string, payload?: unknown) => {
      for (const fn of handlers.get(event) ?? []) {
        fn(payload);
      }
    },
  };

  mockCharts.push(chart);
  return chart;
}

const { connectMock, disconnectMock } = vi.hoisted(() => ({
  connectMock: vi.fn(),
  disconnectMock: vi.fn(),
}));

vi.mock('echarts/core', async (importOriginal) => {
  const actual = await importOriginal<typeof import('echarts/core')>();
  return {
    ...actual,
    connect: connectMock,
    disconnect: disconnectMock,
  };
});

vi.mock('./echartsCore', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./echartsCore')>();
  return {
    ...actual,
    initChart: vi.fn(() => createMockChart()),
  };
});

class MockResizeObserver {
  static instances: MockResizeObserver[] = [];
  callback: ResizeObserverCallback;
  observed: Element[] = [];
  disconnect = vi.fn();

  constructor(callback: ResizeObserverCallback) {
    this.callback = callback;
    MockResizeObserver.instances.push(this);
  }

  observe = vi.fn((el: Element) => {
    this.observed.push(el);
  });

  unobserve = vi.fn();

  trigger() {
    this.callback([], this as unknown as ResizeObserver);
  }
}

function ThemeAwareChartHarness() {
  const { resolvedTheme, setTheme } = useTheme();
  const tokens = readEChartsThemeTokens(resolvedTheme);
  return (
    <div>
      <button type="button" onClick={() => setTheme(resolvedTheme === 'dark' ? 'light' : 'dark')}>
        Toggle theme
      </button>
      <EChartsCanvas
        ariaLabel="CPU chart"
        option={{
          tooltip: buildMatteTooltipOption(tokens),
          series: [
            {
              type: 'line',
              lineStyle: { color: tokens.statusOk },
              data: [[1_700_000_000_000, 42]],
            },
          ],
        }}
      />
    </div>
  );
}

describe('EChartsCanvas', () => {
  let rafQueue: Array<{ id: number; cb: FrameRequestCallback }> = [];
  let nextRafId = 1;

  beforeEach(() => {
    mockCharts.length = 0;
    MockResizeObserver.instances = [];
    rafQueue = [];
    nextRafId = 1;
    localStorage.setItem('theia-theme', 'dark');

    vi.stubGlobal('ResizeObserver', MockResizeObserver);
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
      const id = nextRafId;
      nextRafId += 1;
      rafQueue.push({ id, cb });
      return id;
    });
    vi.stubGlobal('cancelAnimationFrame', (id: number) => {
      rafQueue = rafQueue.filter((item) => item.id !== id);
    });
  });

  afterEach(() => {
    localStorage.clear();
    vi.unstubAllGlobals();
    vi.clearAllMocks();
  });

  function flushRaf() {
    const batch = [...rafQueue];
    rafQueue = [];
    for (const item of batch) {
      item.cb(0);
    }
  }

  it('updates ECharts options cleanly when ThemeProvider switches between dark and light', () => {
    render(
      <ThemeProvider>
        <ThemeAwareChartHarness />
      </ThemeProvider>,
    );

    const chart = mockCharts[0];
    expect(chart).toBeDefined();

    const firstCall = chart.setOption.mock.calls.at(-1);
    expect(firstCall?.[1]).toEqual({ notMerge: true, lazyUpdate: true });
    expect(firstCall?.[0]).toMatchObject({
      animation: false,
      tooltip: { backgroundColor: '#26312d', borderColor: '#485b54' },
      series: [{ lineStyle: { color: '#43d19e' } }],
    });

    fireEvent.click(screen.getByRole('button', { name: 'Toggle theme' }));

    const secondCall = chart.setOption.mock.calls.at(-1);
    expect(secondCall?.[1]).toEqual({ notMerge: true, lazyUpdate: true });
    expect(secondCall?.[0]).toMatchObject({
      animation: false,
      tooltip: { backgroundColor: '#ffffff', borderColor: '#879991' },
      series: [{ lineStyle: { color: '#0c6e50' } }],
    });
  });

  it('disposes the first mount and re-initializes safely under React.StrictMode', () => {
    const { unmount } = render(
      <StrictMode>
        <EChartsCanvas ariaLabel="Strict chart" option={{ series: [] }} />
      </StrictMode>,
    );

    expect(echartsCore.initChart).toHaveBeenCalledTimes(2);
    expect(mockCharts[0].off).toHaveBeenCalledWith('datazoom', expect.any(Function));
    expect(mockCharts[0].dispose).toHaveBeenCalledTimes(1);
    expect(mockCharts[1].dispose).not.toHaveBeenCalled();
    expect(mockCharts[1].setOption).toHaveBeenCalled();

    unmount();
    expect(mockCharts[1].dispose).toHaveBeenCalledTimes(1);
  });

  it('skips ResizeObserver resize at 0x0 and coalesces non-zero resizes in rAF', () => {
    const { unmount } = render(<EChartsCanvas ariaLabel="Resize chart" option={{ series: [] }} />);

    const chart = mockCharts[0];
    const observer = MockResizeObserver.instances[0];
    const chartEl = screen.getByRole('img', { name: 'Resize chart' });

    const rectSpy = vi.spyOn(chartEl, 'getBoundingClientRect');
    rectSpy.mockReturnValue({
      width: 0,
      height: 0,
      top: 0,
      left: 0,
      right: 0,
      bottom: 0,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    observer.trigger();
    flushRaf();
    expect(chart.resize).not.toHaveBeenCalled();

    rectSpy.mockReturnValue({
      width: 640,
      height: 240,
      top: 0,
      left: 0,
      right: 640,
      bottom: 240,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    observer.trigger();
    observer.trigger();
    expect(rafQueue).toHaveLength(1);
    flushRaf();
    expect(chart.resize).toHaveBeenCalledTimes(1);

    // Pending rAF is cancelled on unmount.
    observer.trigger();
    expect(rafQueue).toHaveLength(1);
    unmount();
    expect(rafQueue).toHaveLength(0);
    expect(observer.disconnect).toHaveBeenCalledTimes(1);
  });

  it('ref-counts connectChartGroup and disconnectChartGroup across sibling panels', () => {
    const first = render(
      <EChartsCanvas ariaLabel="Panel A" syncGroup="fleet-sync" option={{ series: [] }} />,
    );
    expect(mockCharts[0].group).toBe('fleet-sync');
    expect(echartsCore.getChartGroupCount('fleet-sync')).toBe(1);
    expect(connectMock).toHaveBeenCalledWith('fleet-sync');

    const second = render(
      <EChartsCanvas ariaLabel="Panel B" syncGroup="fleet-sync" option={{ series: [] }} />,
    );
    expect(mockCharts[1].group).toBe('fleet-sync');
    expect(echartsCore.getChartGroupCount('fleet-sync')).toBe(2);

    first.unmount();
    expect(mockCharts[0].group).toBe('');
    expect(echartsCore.getChartGroupCount('fleet-sync')).toBe(1);
    expect(disconnectMock).not.toHaveBeenCalled();

    second.unmount();
    expect(mockCharts[1].group).toBe('');
    expect(echartsCore.getChartGroupCount('fleet-sync')).toBe(0);
    expect(disconnectMock).toHaveBeenCalledWith('fleet-sync');
  });

  it('handles ZRender pointer drag-zoom and emits normalized [startIso, endIso]', () => {
    const onBrushRange = vi.fn();
    render(
      <EChartsCanvas
        ariaLabel="Drag chart"
        option={{ series: [] }}
        enableTimeDragZoom
        onBrushRange={onBrushRange}
      />,
    );

    const chart = mockCharts[0];
    const baseMs = 1_700_000_000_000;

    // Outside grid click is ignored.
    chart.containPixel.mockReturnValueOnce(false);
    act(() => {
      chart.zr.emit('mousedown', { offsetX: 10, offsetY: 10 });
      chart.zr.emit('mouseup', { offsetX: 60 });
    });
    expect(onBrushRange).not.toHaveBeenCalled();

    // Drag shorter than 8px is ignored.
    act(() => {
      chart.zr.emit('mousedown', { offsetX: 20, offsetY: 40 });
      chart.zr.emit('mousemove', { offsetX: 25 });
      chart.zr.emit('mouseup', { offsetX: 25 });
    });
    expect(onBrushRange).not.toHaveBeenCalled();

    // Valid forward drag shows overlay and emits [startIso, endIso].
    act(() => {
      chart.zr.emit('mousedown', { offsetX: 10, offsetY: 40 });
      chart.zr.emit('mousemove', { offsetX: 50 });
    });
    const overlay = screen.getByTestId('echarts-drag-zoom-overlay');
    expect(overlay).toHaveStyle({ left: '10px', width: '40px' });

    act(() => {
      chart.zr.emit('mouseup', { offsetX: 50 });
    });
    expect(screen.queryByTestId('echarts-drag-zoom-overlay')).not.toBeInTheDocument();
    expect(onBrushRange).toHaveBeenLastCalledWith(
      new Date(baseMs + 10_000).toISOString(),
      new Date(baseMs + 50_000).toISOString(),
    );

    // Reverse drag (right-to-left) still emits chronological [startIso, endIso] via globalout.
    act(() => {
      chart.zr.emit('mousedown', { offsetX: 80, offsetY: 40 });
      chart.zr.emit('mousemove', { offsetX: 30 });
      chart.zr.emit('globalout');
    });
    expect(onBrushRange).toHaveBeenLastCalledWith(
      new Date(baseMs + 30_000).toISOString(),
      new Date(baseMs + 80_000).toISOString(),
    );
  });

  it('emits [startIso, endIso] and resets range on valid datazoom events only', () => {
    const onBrushRange = vi.fn();
    render(
      <EChartsCanvas ariaLabel="Zoom chart" option={{ series: [] }} onBrushRange={onBrushRange} />,
    );

    const chart = mockCharts[0];
    const startMs = 1_700_000_000_000;
    const endMs = 1_700_000_300_000;

    // Direct numeric payload.
    chart.emit('datazoom', { startValue: startMs, endValue: endMs });
    expect(onBrushRange).toHaveBeenLastCalledWith(
      new Date(startMs).toISOString(),
      new Date(endMs).toISOString(),
    );
    expect(chart.dispatchAction).toHaveBeenLastCalledWith({
      type: 'dataZoom',
      start: 0,
      end: 100,
    });

    // Batch ISO string payload.
    const isoStart = '2026-12-31T00:00:00.000Z';
    const isoEnd = '2026-12-31T00:10:00.000Z';
    chart.emit('datazoom', { batch: [{ startValue: isoStart, endValue: isoEnd }] });
    expect(onBrushRange).toHaveBeenLastCalledWith(isoStart, isoEnd);
    expect(onBrushRange).toHaveBeenCalledTimes(2);

    // Invalid / reversed payloads are ignored.
    chart.emit('datazoom', { startValue: endMs, endValue: startMs });
    chart.emit('datazoom', { startValue: null, endValue: endMs });
    expect(onBrushRange).toHaveBeenCalledTimes(2);
    expect(chart.dispatchAction).toHaveBeenCalledTimes(2);
  });

  it('falls back to theme defaults during Dark/Light data-theme transition and escapes HTML safely', () => {
    // Simulate DOM still holding dark CSS vars when resolvedTheme flips to light.
    document.documentElement.setAttribute('data-theme', 'dark');
    document.documentElement.style.setProperty('--theia-text-primary', '#eef3f1');
    document.documentElement.style.setProperty('--theia-surface', '#151b19');

    try {
      const lightDuringTransition = readEChartsThemeTokens('light');
      expect(lightDuringTransition.textPrimary).toBe('#121c18');
      expect(lightDuringTransition.surface).toBe('#ffffff');
    } finally {
      document.documentElement.style.removeProperty('--theia-text-primary');
      document.documentElement.style.removeProperty('--theia-surface');
      document.documentElement.removeAttribute('data-theme');
    }

    expect(escapeHtml('Download | <pppoe-alice> & "wan\'s"')).toBe(
      'Download | &lt;pppoe-alice&gt; &amp; &quot;wan&#39;s&quot;',
    );
    expect(escapeHtml('<img src=x onerror=alert(1)>')).toBe('&lt;img src=x onerror=alert(1)&gt;');
  });

  it('rejects drag-zoom on category axes or sub-2000 category indices', () => {
    const onBrushRange = vi.fn();
    render(
      <EChartsCanvas
        ariaLabel="Category chart"
        option={{ xAxis: { type: 'category', data: ['A', 'B', 'C'] }, series: [] }}
        enableTimeDragZoom
        onBrushRange={onBrushRange}
      />,
    );

    const chart = mockCharts[0];
    chart.convertFromPixel.mockImplementation((_finder: unknown, px: number) => (px < 40 ? 0 : 2));

    act(() => {
      chart.zr.emit('mousedown', { offsetX: 10, offsetY: 40 });
      chart.zr.emit('mousemove', { offsetX: 60 });
      chart.zr.emit('mouseup', { offsetX: 60 });
    });
    expect(onBrushRange).not.toHaveBeenCalled();

    // Even without explicit category xAxis, integer indices (< 946684800000 ms) are rejected.
    const onBrushRange2 = vi.fn();
    render(
      <EChartsCanvas
        ariaLabel="Index chart"
        option={{ series: [] }}
        enableTimeDragZoom
        onBrushRange={onBrushRange2}
      />,
    );
    const chart2 = mockCharts[1];
    chart2.convertFromPixel.mockImplementation((_finder: unknown, px: number) => (px < 40 ? 1 : 5));
    act(() => {
      chart2.zr.emit('mousedown', { offsetX: 10, offsetY: 40 });
      chart2.zr.emit('mousemove', { offsetX: 60 });
      chart2.zr.emit('mouseup', { offsetX: 60 });
    });
    expect(onBrushRange2).not.toHaveBeenCalled();
  });
});
