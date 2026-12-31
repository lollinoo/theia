/**
 * ECharts 220° semicircular Gauge panel renderer with segmented threshold bands,
 * tabular JetBrains Mono readout, and color-blind-safe StatusGlyph badge.
 */
import { useMemo } from 'react';
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import { useTheme } from '../../../../contexts/ThemeContext';
import { Badge, StatusGlyph } from '../../../ui';
import { EChartsCanvas } from '../../charts/EChartsCanvas';
import type { TheiaChartOption } from '../../charts/echartsCore';
import { type EChartsResolvedTokens, readEChartsThemeTokens } from '../../charts/echartsTheme';
import type { PanelDataResult } from '../panelDataFetcher';
import { applyValueMappings, evaluateThreshold, resolveSemanticColor } from '../thresholds';
import { formatUnitValue, reduceSeriesValue } from '../unitFormat';
import { formatLegendTemplate } from '../variableInterpolation';

export interface GaugePanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  height?: number;
}

interface GaugeTile {
  key: string;
  label?: string;
  numericVal: number | null;
  displayText: string;
  semantic: ReturnType<typeof resolveSemanticColor>;
  option: TheiaChartOption;
}

function buildGaugeOption(
  numericVal: number | null,
  displayText: string,
  minVal: number,
  maxVal: number,
  colorStops: Array<[number, string]>,
  semanticHex: string,
  tokens: EChartsResolvedTokens,
  compact: boolean,
): TheiaChartOption {
  const clampedValue =
    numericVal === null ? minVal : Math.max(minVal, Math.min(maxVal, numericVal));

  return {
    animation: false,
    series: [
      {
        type: 'gauge',
        startAngle: 200,
        endAngle: -20,
        min: minVal,
        max: maxVal,
        radius: '92%',
        center: ['50%', '62%'],
        progress: {
          show: true,
          width: compact ? 7 : 10,
          itemStyle: { color: semanticHex },
        },
        pointer: { show: false },
        axisLine: {
          lineStyle: {
            width: compact ? 7 : 10,
            color: colorStops,
            opacity: 0.25,
          },
        },
        axisTick: { show: false },
        splitLine: { show: false },
        axisLabel: { show: false },
        title: { show: false },
        detail: {
          offsetCenter: [0, '-6%'],
          fontSize: compact ? 14 : 20,
          fontWeight: 600,
          fontFamily: tokens.fontMono,
          color: tokens.textPrimary,
          formatter: () => displayText,
        },
        data: [{ value: clampedValue }],
      },
    ],
  };
}

/** Renders a 220° semicircular ECharts gauge panel (single or compact multi-series grid). */
export function GaugePanel({ panel, data, height = 200 }: GaugePanelProps) {
  const { resolvedTheme } = useTheme();
  const tokens = useMemo(() => readEChartsThemeTokens(resolvedTheme), [resolvedTheme]);
  const opts = panel.options ?? {};

  const tiles = useMemo<GaugeTile[]>(() => {
    const minVal = typeof opts.min === 'number' && Number.isFinite(opts.min) ? opts.min : 0;
    const maxVal =
      typeof opts.max === 'number' && Number.isFinite(opts.max) && opts.max > minVal
        ? opts.max
        : 100;
    const span = maxVal - minVal || 1;

    const sortedSteps = [...(opts.thresholds?.steps ?? [])].sort((a, b) => {
      const av = a.value === null ? Number.NEGATIVE_INFINITY : a.value;
      const bv = b.value === null ? Number.NEGATIVE_INFINITY : b.value;
      return av - bv;
    });

    const colorStops: Array<[number, string]> = [];
    if (sortedSteps.length > 0) {
      for (let i = 0; i < sortedSteps.length; i += 1) {
        const nextStep = sortedSteps[i + 1];
        const upper =
          nextStep && typeof nextStep.value === 'number'
            ? Math.max(0.01, Math.min(1, (nextStep.value - minVal) / span))
            : 1;
        const hex = resolveSemanticColor(sortedSteps[i].color, tokens).hex;
        if (colorStops.length === 0 || upper > colorStops[colorStops.length - 1][0]) {
          colorStops.push([upper, hex]);
        }
      }
    }
    if (colorStops.length === 0) {
      colorStops.push([1, tokens.primary]);
    }

    const entries = data.metricsResults.flatMap((targetRes) =>
      targetRes.series.map((series, idx) => ({ targetRes, series, idx })),
    );

    if (entries.length === 0) {
      const mapped = applyValueMappings(null, opts.value_mappings);
      const step = evaluateThreshold(null, opts.thresholds);
      const sem = resolveSemanticColor(mapped.color ?? step?.color ?? 'primary', tokens);
      const text =
        mapped.matched && mapped.text.trim().length > 0
          ? mapped.text
          : formatUnitValue(null, opts.unit, opts.decimals);
      return [
        {
          key: 'empty',
          numericVal: null,
          displayText: text,
          semantic: sem,
          option: buildGaugeOption(null, text, minVal, maxVal, colorStops, sem.hex, tokens, false),
        },
      ];
    }

    const compact = entries.length > 1;
    return entries.map(({ targetRes, series, idx }, globalIdx) => {
      const val = reduceSeriesValue(series.values, opts.reduce_calc ?? 'lastNotNull');
      const mapped = applyValueMappings(val, opts.value_mappings);
      const step = evaluateThreshold(val, opts.thresholds);
      const colorKey = mapped.color ?? step?.color ?? 'primary';
      const sem = resolveSemanticColor(colorKey, tokens);
      const unit = targetRes.target.unit ?? opts.unit;
      const text =
        mapped.matched && mapped.text.trim().length > 0
          ? mapped.text
          : formatUnitValue(val, unit, opts.decimals);
      const label = compact
        ? formatLegendTemplate(targetRes.target.legend_format, series.metric, globalIdx)
        : undefined;

      return {
        key: `${targetRes.refId}:${idx}`,
        label,
        numericVal: val,
        displayText: text,
        semantic: sem,
        option: buildGaugeOption(val, text, minVal, maxVal, colorStops, sem.hex, tokens, compact),
      };
    });
  }, [data.metricsResults, opts, tokens]);

  if (tiles.length > 1) {
    return (
      <div
        data-testid={`panel-gauge-${panel.id}`}
        className="grid h-full grid-cols-2 gap-2 overflow-auto sm:grid-cols-3"
      >
        {tiles.map((tile, idx) => (
          <div
            key={tile.key}
            className="flex flex-col items-center justify-between rounded-lg border border-outline bg-surface-container/40 p-1.5"
          >
            {tile.label && (
              <span className="max-w-full truncate text-[11px] font-medium text-on-bg-secondary">
                {tile.label}
              </span>
            )}
            <div className="w-full">
              <EChartsCanvas
                option={tile.option}
                height={96}
                ariaLabel={`${panel.title} ${tile.label ?? ''} gauge reading ${tile.displayText}`.trim()}
                testId={`echarts-gauge-${panel.id}-${idx}`}
              />
            </div>
            <Badge tone={tile.semantic.tone} mono>
              <StatusGlyph status={tile.semantic.glyph} size={8} />
              <span>{tile.displayText}</span>
            </Badge>
          </div>
        ))}
      </div>
    );
  }

  const primary = tiles[0];
  return (
    <div
      data-testid={`panel-gauge-${panel.id}`}
      className="flex h-full flex-col items-center justify-center gap-1"
    >
      <div className="w-full flex-1">
        <EChartsCanvas
          option={primary.option}
          height={Math.max(130, height - 28)}
          ariaLabel={`${panel.title} gauge reading ${primary.displayText}`}
          testId={`echarts-gauge-${panel.id}`}
        />
      </div>
      <div className="flex items-center justify-center pb-1">
        <Badge tone={primary.semantic.tone} mono>
          <StatusGlyph status={primary.semantic.glyph} size={9} />
          <span>{primary.displayText}</span>
        </Badge>
      </div>
    </div>
  );
}
