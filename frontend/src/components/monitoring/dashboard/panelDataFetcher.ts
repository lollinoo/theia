/**
 * Dispatches dashboard panel targets to the Monitoring Metrics and Logs APIs,
 * applying variable interpolation, datasource UID resolution, and default-system omission.
 */
import type {
  DashboardPanel,
  DashboardVariable,
  PanelLogQuery,
  PanelTarget,
} from '../../../api/monitoringDashboards';
import {
  type MetricsSeries,
  type MonitoringDatasource,
  queryMonitoringMetrics,
  queryMonitoringRawLogs,
} from '../../../api/monitoringDatasources';
import {
  fetchMonitoringLogAggregations,
  fetchMonitoringLogHistogram,
  type LogAggregationsResponse,
  type LogDirection,
  type LogEntryDTO,
  type LogHistogramResponse,
  type LogQueryFilter,
  type LogSeverity,
  type LogSummaryCounts,
  queryMonitoringLogs,
} from '../../../api/monitoringLogs';
import {
  type DashboardTimeContext,
  type DashboardVariableValues,
  interpolateTemplate,
  isAllSentinel,
  omitIfEmpty,
} from './variableInterpolation';

export interface PanelDataContext extends DashboardTimeContext {
  variables: DashboardVariable[];
  variableValues: DashboardVariableValues;
  datasources?: MonitoringDatasource[];
}

export interface PanelTargetMetricsResult {
  refId: string;
  target: PanelTarget;
  series: MetricsSeries[];
  warnings?: string[];
}

export interface PanelDataResult {
  kind: 'metrics' | 'logs';
  metricsResults: PanelTargetMetricsResult[];
  logsEntries?: LogEntryDTO[];
  logsHasMore?: boolean;
  logsHistogram?: LogHistogramResponse;
  logsAggregations?: LogAggregationsResponse;
  logsSummary?: LogSummaryCounts;
  warnings: string[];
}

export interface FetchPanelDataOptions {
  logsLimit?: number;
  logsDirection?: LogDirection;
}

/**
 * Resolves a panel/target `datasource_uid` into a concrete `datasource_id`.
 * OMITS `datasource_id` (returns `undefined`) ONLY when the resolved datasource is the
 * active default system datasource (`ds.is_system && ds.is_default`), or when no explicit
 * datasource was requested.
 */
export function resolveDatasourceId(
  rawUid: string | undefined,
  kind: 'metrics' | 'logs',
  ctx: PanelDataContext,
): string | undefined {
  const interpolated = rawUid
    ? interpolateTemplate(rawUid, ctx.variableValues, ctx.variables, ctx, 'text').trim()
    : '';
  const list = ctx.datasources ?? [];

  if (!interpolated || interpolated === 'All' || isAllSentinel(interpolated)) {
    const defaultDs = list.find((ds) => ds.kind === kind && ds.is_default);
    if (!defaultDs || (defaultDs.is_system && defaultDs.is_default)) {
      return undefined;
    }
    return defaultDs.id;
  }

  const matched = list.find(
    (ds) => ds.uid === interpolated || ds.id === interpolated || ds.name === interpolated,
  );
  if (!matched) {
    return interpolated;
  }
  if (matched.is_system && matched.is_default) {
    return undefined;
  }
  return matched.id;
}

function splitMultiToken(raw: string | undefined): string[] | undefined {
  if (!raw) return undefined;
  const trimmed = raw.trim();
  if (!trimmed || trimmed === '.*' || trimmed === 'All' || isAllSentinel(trimmed)) {
    return undefined;
  }
  const parts = trimmed
    .split(/[|,]/)
    .map((part) => part.trim())
    .filter((part) => part.length > 0 && part !== '.*' && !isAllSentinel(part));
  return parts.length > 0 ? parts : undefined;
}

function interpolateLogFilter(
  logQuery: PanelLogQuery,
  datasourceId: string | undefined,
  ctx: PanelDataContext,
): LogQueryFilter {
  const interpText = (val?: string) =>
    val ? interpolateTemplate(val, ctx.variableValues, ctx.variables, ctx, 'text') : undefined;

  const filter: LogQueryFilter = {};
  if (datasourceId) filter.datasource_id = datasourceId;
  if (logQuery.source_type) filter.source_type = logQuery.source_type;

  const deviceIds = splitMultiToken(interpText(logQuery.device_id));
  if (deviceIds) filter.device_ids = deviceIds;

  const areaIds = splitMultiToken(interpText(logQuery.area_id));
  if (areaIds) filter.area_ids = areaIds;

  const vendors = splitMultiToken(interpText(logQuery.vendor));
  if (vendors) filter.vendors = vendors;

  if (Array.isArray(logQuery.severities) && logQuery.severities.length > 0) {
    const resolvedSev = logQuery.severities
      .flatMap((s) => splitMultiToken(interpText(s)) ?? [])
      .filter((s): s is LogSeverity =>
        ['critical', 'error', 'warning', 'info', 'debug'].includes(s),
      );
    if (resolvedSev.length > 0) filter.severities = resolvedSev;
  }

  const rawTopics =
    typeof logQuery.topics === 'string'
      ? [logQuery.topics]
      : Array.isArray(logQuery.topics)
        ? logQuery.topics
        : [];
  if (rawTopics.length > 0) {
    const resolvedTopics = rawTopics.flatMap((t) => splitMultiToken(interpText(t)) ?? []);
    if (resolvedTopics.length > 0) filter.topics = resolvedTopics;
  }

  const search = omitIfEmpty(interpText(logQuery.search));
  if (search) filter.search = search;

  const includeRegex = omitIfEmpty(interpText(logQuery.include_regex));
  if (includeRegex) filter.include_regex = includeRegex;

  const excludeRegex = omitIfEmpty(interpText(logQuery.exclude_regex));
  if (excludeRegex) filter.exclude_regex = excludeRegex;

  return filter;
}

/**
 * Fetches telemetry data for all visible targets of a dashboard panel.
 * Supports metrics (range/instant PromQL) and logs (stream/histogram/count/top_stats/raw).
 */
export async function fetchPanelData(
  panel: DashboardPanel,
  ctx: PanelDataContext,
  signal?: AbortSignal,
  options: FetchPanelDataOptions = {},
): Promise<PanelDataResult> {
  const visibleTargets = (panel.targets ?? []).filter((target) => !target.hide);
  if (visibleTargets.length === 0) {
    return {
      kind: panel.type === 'logs' ? 'logs' : 'metrics',
      metricsResults: [],
      warnings: [],
    };
  }

  const primaryKind = visibleTargets[0]?.kind ?? (panel.type === 'logs' ? 'logs' : 'metrics');

  if (primaryKind === 'logs') {
    const target = visibleTargets[0];
    const datasourceId = resolveDatasourceId(panel.datasource_uid, 'logs', ctx);

    // Raw LogsQL/LogQL query fallback when target.expr is specified without structured log_query.
    if (!target.log_query && target.expr?.trim()) {
      const expr = interpolateTemplate(
        target.expr,
        ctx.variableValues,
        ctx.variables,
        ctx,
        'logsql',
      );
      const rawRes = await queryMonitoringRawLogs(
        {
          datasource_id: datasourceId,
          query: expr,
          start: ctx.startIso,
          end: ctx.endIso,
          limit: options.logsLimit ?? panel.options?.logs_options?.page_size ?? 200,
          direction: options.logsDirection ?? panel.options?.logs_options?.sort_order ?? 'desc',
        },
        { signal },
      );
      return {
        kind: 'logs',
        metricsResults: [],
        logsEntries: rawRes.entries,
        logsHasMore: rawRes.has_more,
        warnings: [],
      };
    }

    const logQuery: PanelLogQuery = target.log_query ?? { mode: 'stream' };
    const filter = interpolateLogFilter(logQuery, datasourceId, ctx);

    switch (logQuery.mode) {
      case 'histogram': {
        const step = logQuery.step
          ? interpolateTemplate(logQuery.step, ctx.variableValues, ctx.variables, ctx, 'text')
          : undefined;
        const histogram = await fetchMonitoringLogHistogram(
          {
            ...filter,
            start: ctx.startIso,
            end: ctx.endIso,
            step: omitIfEmpty(step),
            group_by: logQuery.group_by ?? 'topic',
            max_series: logQuery.limit ?? 12,
          },
          { signal },
        );
        return {
          kind: 'logs',
          metricsResults: [],
          logsHistogram: histogram,
          logsSummary: histogram.summary,
          warnings: [],
        };
      }

      case 'count':
      case 'top_stats': {
        const aggregations = await fetchMonitoringLogAggregations(
          {
            ...filter,
            start: ctx.startIso,
            end: ctx.endIso,
            top_limit: logQuery.limit ?? 10,
          },
          { signal },
        );
        return {
          kind: 'logs',
          metricsResults: [],
          logsAggregations: aggregations,
          logsSummary: aggregations.summary,
          warnings: [],
        };
      }

      default: {
        const limit =
          options.logsLimit ?? logQuery.limit ?? panel.options?.logs_options?.page_size ?? 200;
        const direction =
          options.logsDirection ?? panel.options?.logs_options?.sort_order ?? 'desc';
        const queryRes = await queryMonitoringLogs(
          {
            ...filter,
            start: ctx.startIso,
            end: ctx.endIso,
            limit,
            direction,
            include_summary: true,
          },
          { signal },
        );
        return {
          kind: 'logs',
          metricsResults: [],
          logsEntries: queryRes.entries,
          logsHasMore: queryRes.has_more,
          logsSummary: queryRes.summary,
          warnings: [],
        };
      }
    }
  }

  // Metrics targets
  const datasourceId = resolveDatasourceId(panel.datasource_uid, 'metrics', ctx);
  const warnings: string[] = [];

  const metricsResults = await Promise.all(
    visibleTargets.map(async (target): Promise<PanelTargetMetricsResult> => {
      const expr = interpolateTemplate(
        target.expr ?? '',
        ctx.variableValues,
        ctx.variables,
        ctx,
        'promql',
      ).trim();

      if (!expr) {
        return { refId: target.ref_id, target, series: [] };
      }

      const preferInstant =
        target.instant === true ||
        (target.instant !== false && (panel.type === 'table' || panel.type === 'bargauge'));

      const response = await queryMonitoringMetrics(
        {
          datasource_id: datasourceId,
          query: expr,
          query_type: preferInstant ? 'instant' : 'range',
          ...(preferInstant
            ? { time: ctx.endIso }
            : {
                start: ctx.startIso,
                end: ctx.endIso,
                ...(ctx.stepSeconds ? { step: `${ctx.stepSeconds}s` } : {}),
              }),
        },
        { signal },
      );

      if (response.warnings && response.warnings.length > 0) {
        warnings.push(...response.warnings);
      }

      return {
        refId: target.ref_id,
        target,
        series: response.series,
        warnings: response.warnings,
      };
    }),
  );

  return {
    kind: 'metrics',
    metricsResults,
    warnings,
  };
}
