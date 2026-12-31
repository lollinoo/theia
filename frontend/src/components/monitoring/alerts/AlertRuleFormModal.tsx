/**
 * Create & Edit modal for Monitoring Alert Rules (Milestone 6).
 * Aligned 1:1 with AlertRule / CreateAlertRuleInput / UpdateAlertRuleInput, locks
 * immutable fields on built-in presets, supports full and redacted channel lists,
 * and includes an inline Test Rule dry-run preview.
 */
import { type FormEvent, useEffect, useId, useMemo, useState } from 'react';
import {
  type AlertCondition,
  type AlertConditionOperator,
  type AlertRule,
  type AlertRuleKind,
  type AlertRuleTestResult,
  type AlertSeverity,
  type CreateAlertRuleInput,
  createMonitoringAlertRule,
  type NotificationChannel,
  type TestAlertRuleInput,
  testMonitoringAlertRuleById,
  testMonitoringAlertRuleDraft,
  type UpdateAlertRuleInput,
  updateMonitoringAlertRule,
} from '../../../api/monitoringAlerts';
import type { MonitoringDatasource } from '../../../api/monitoringDatasources';
import type { Device } from '../../../types/api';
import { MaterialIcon } from '../../MaterialIcon';
import { ModalDialog } from '../../ModalDialog';
import {
  Badge,
  Button,
  FormField,
  IconButton,
  InlineNotice,
  Input,
  Select,
  StatusBadge,
  Textarea,
} from '../../ui';

export interface AlertRuleFormModalProps {
  open: boolean;
  editing: AlertRule | null;
  datasources: MonitoringDatasource[];
  channels: NotificationChannel[];
  channelsRedacted?: boolean;
  channelsUnavailable?: boolean;
  devices: Device[];
  onClose: () => void;
  onSaved: () => Promise<void> | void;
}

const METRIC_OPERATORS: AlertConditionOperator[] = ['>', '>=', '<', '<=', '==', '!=', 'present'];
const LOG_OPERATORS: AlertConditionOperator[] = ['>', '>=', '<', '<=', '==', '!='];
const LOG_SEVERITY_OPTIONS = ['critical', 'error', 'warning', 'info', 'debug'] as const;
const GROUP_BY_OPTIONS = [
  { value: '', label: 'Fleet-wide (no grouping)' },
  { value: 'device_id', label: 'Device ID' },
  { value: 'hostname', label: 'Hostname' },
  { value: 'source_ip', label: 'Source IP' },
  { value: 'topic', label: 'Topic' },
  { value: 'severity', label: 'Severity' },
] as const;

function supportsHysteresis(operator: AlertConditionOperator): boolean {
  return operator === '>' || operator === '>=' || operator === '<' || operator === '<=';
}

function parseOptionalNumber(raw: string): { value: number | null; valid: boolean } {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { value: null, valid: true };
  }
  const num = Number(trimmed);
  if (!Number.isFinite(num)) {
    return { value: null, valid: false };
  }
  return { value: num, valid: true };
}

function parseWholeNumber(raw: string, min: number, max: number): number | null {
  const parsed = Number.parseInt(raw.trim(), 10);
  if (!Number.isFinite(parsed) || parsed < min || parsed > max) {
    return null;
  }
  return parsed;
}

function formatSampleValue(value: number | null): string {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return '—';
  }
  return Number.isInteger(value) ? String(value) : value.toFixed(2);
}

/** Renders the accessible Create/Edit Alert Rule modal with dry-run testing. */
export function AlertRuleFormModal({
  open,
  editing,
  datasources,
  channels,
  channelsRedacted = false,
  channelsUnavailable = false,
  devices,
  onClose,
  onSaved,
}: AlertRuleFormModalProps) {
  const titleId = useId();
  const isEdit = editing !== null;
  const isBuiltin = Boolean(editing?.is_builtin);

  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [ruleGroup, setRuleGroup] = useState('custom');
  const [kind, setKind] = useState<AlertRuleKind>('metric');
  const [datasourceId, setDatasourceId] = useState('');
  const [queryExpr, setQueryExpr] = useState('');

  const [operator, setOperator] = useState<AlertConditionOperator>('>');
  const [threshold, setThreshold] = useState('80');
  const [resolveThreshold, setResolveThreshold] = useState('');

  // Log-specific condition fields
  const [logWindowSeconds, setLogWindowSeconds] = useState('300');
  const [logSourceType, setLogSourceType] = useState('');
  const [logSeverities, setLogSeverities] = useState<string[]>([]);
  const [logTopics, setLogTopics] = useState('');
  const [logPattern, setLogPattern] = useState('');
  const [groupBy, setGroupBy] = useState('');
  const [logDeviceId, setLogDeviceId] = useState('');

  // Timings & behavior
  const [evalIntervalSeconds, setEvalIntervalSeconds] = useState('60');
  const [forSeconds, setForSeconds] = useState('60');
  const [resolveForSeconds, setResolveForSeconds] = useState('0');
  const [repeatIntervalSeconds, setRepeatIntervalSeconds] = useState('14400');
  const [severity, setSeverity] = useState<AlertSeverity>('warning');
  const [summaryAnnotation, setSummaryAnnotation] = useState('');
  const [descriptionAnnotation, setDescriptionAnnotation] = useState('');
  const [channelIds, setChannelIds] = useState<string[]>([]);
  const [notifyOnResolve, setNotifyOnResolve] = useState(true);
  const [enabled, setEnabled] = useState(true);

  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<AlertRuleTestResult | null>(null);

  useEffect(() => {
    if (!open) return;

    if (editing) {
      setName(editing.name);
      setDescription(editing.description);
      setRuleGroup(editing.rule_group || 'custom');
      setKind(editing.kind);
      setDatasourceId(editing.datasource_id ?? '');
      setQueryExpr(editing.query_expr);
      setOperator(editing.condition.operator);
      setThreshold(
        typeof editing.condition.threshold === 'number' ? String(editing.condition.threshold) : '',
      );
      setResolveThreshold(
        typeof editing.condition.resolve_threshold === 'number'
          ? String(editing.condition.resolve_threshold)
          : '',
      );
      setLogWindowSeconds(String(editing.condition.log_window_seconds ?? 300));
      setLogSourceType(editing.condition.log_source_type ?? '');
      setLogSeverities(editing.condition.log_severities ?? []);
      setLogTopics((editing.condition.log_topics ?? []).join(', '));
      setLogPattern(editing.condition.log_pattern ?? '');
      setGroupBy(editing.condition.group_by ?? '');
      setLogDeviceId(editing.condition.log_device_id ?? '');
      setEvalIntervalSeconds(String(editing.eval_interval_seconds));
      setForSeconds(String(editing.for_seconds));
      setResolveForSeconds(String(editing.resolve_for_seconds));
      setRepeatIntervalSeconds(String(editing.repeat_interval_seconds));
      setSeverity(editing.severity);
      setSummaryAnnotation(editing.annotations.summary ?? '');
      setDescriptionAnnotation(editing.annotations.description ?? '');
      setChannelIds(editing.channel_ids);
      setNotifyOnResolve(editing.notify_on_resolve);
      setEnabled(editing.enabled);
    } else {
      setName('');
      setDescription('');
      setRuleGroup('custom');
      setKind('metric');
      setDatasourceId('');
      setQueryExpr('');
      setOperator('>');
      setThreshold('80');
      setResolveThreshold('');
      setLogWindowSeconds('300');
      setLogSourceType('');
      setLogSeverities([]);
      setLogTopics('');
      setLogPattern('');
      setGroupBy('');
      setLogDeviceId('');
      setEvalIntervalSeconds('60');
      setForSeconds('60');
      setResolveForSeconds('0');
      setRepeatIntervalSeconds('14400');
      setSeverity('warning');
      setSummaryAnnotation('');
      setDescriptionAnnotation('');
      setChannelIds([]);
      setNotifyOnResolve(true);
      setEnabled(true);
    }
    setFormError(null);
    setTestResult(null);
  }, [editing, open]);

  const matchingDatasources = useMemo(() => {
    const targetKind = kind === 'metric' ? 'metrics' : 'logs';
    return datasources.filter((ds) => ds.kind === targetKind);
  }, [datasources, kind]);

  const hasUnknownDatasource = Boolean(
    datasourceId && !matchingDatasources.some((ds) => ds.id === datasourceId),
  );

  const sortedDevices = useMemo(
    () =>
      [...devices].sort((a, b) =>
        (a.hostname || a.ip || a.id).localeCompare(b.hostname || b.ip || b.id),
      ),
    [devices],
  );

  const knownChannelIds = useMemo(() => new Set(channels.map((ch) => ch.id)), [channels]);
  const unknownAttachedChannelIds = useMemo(
    () => channelIds.filter((id) => !knownChannelIds.has(id)),
    [channelIds, knownChannelIds],
  );

  const handleKindChange = (nextKind: AlertRuleKind) => {
    setKind(nextKind);
    setDatasourceId('');
    if (nextKind === 'log' && operator === 'present') {
      setOperator('>=');
    }
  };

  const toggleLogSeverity = (value: string) => {
    setLogSeverities((prev) =>
      prev.includes(value) ? prev.filter((item) => item !== value) : [...prev, value],
    );
  };

  const toggleChannelId = (id: string) => {
    setChannelIds((prev) =>
      prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id],
    );
  };

  const buildCondition = (): { condition?: AlertCondition; error?: string } => {
    const condition: AlertCondition = { operator };

    if (operator !== 'present') {
      const parsedThreshold = parseOptionalNumber(threshold);
      if (!parsedThreshold.valid || parsedThreshold.value === null) {
        return { error: 'Threshold must be a valid finite number for this operator.' };
      }
      condition.threshold = parsedThreshold.value;

      if (supportsHysteresis(operator)) {
        const parsedResolve = parseOptionalNumber(resolveThreshold);
        if (!parsedResolve.valid) {
          return { error: 'Resolve threshold must be a valid finite number.' };
        }
        if (parsedResolve.value !== null) {
          if (
            (operator === '>' || operator === '>=') &&
            parsedResolve.value >= parsedThreshold.value
          ) {
            return {
              error: 'Resolve threshold must be strictly less than threshold for > / >=.',
            };
          }
          if (
            (operator === '<' || operator === '<=') &&
            parsedResolve.value <= parsedThreshold.value
          ) {
            return {
              error: 'Resolve threshold must be strictly greater than threshold for < / <=.',
            };
          }
          condition.resolve_threshold = parsedResolve.value;
        }
      }
    }

    if (kind === 'log') {
      const parsedWindow = parseWholeNumber(logWindowSeconds, 15, 86400);
      if (parsedWindow === null) {
        return { error: 'Log window must be between 15 and 86400 seconds.' };
      }
      condition.log_window_seconds = parsedWindow;

      if (logSourceType) condition.log_source_type = logSourceType;
      if (logSeverities.length > 0) condition.log_severities = logSeverities;
      const topics = logTopics
        .split(',')
        .map((item) => item.trim())
        .filter(Boolean);
      if (topics.length > 0) condition.log_topics = topics;
      if (logPattern.trim()) condition.log_pattern = logPattern.trim();
      if (groupBy) condition.group_by = groupBy;
      if (logDeviceId) condition.log_device_id = logDeviceId;

      if (
        !queryExpr.trim() &&
        logSeverities.length === 0 &&
        topics.length === 0 &&
        !logPattern.trim()
      ) {
        return {
          error:
            'Log rules require at least one of query expression, severities, topics, or pattern.',
        };
      }
    }

    return { condition };
  };

  const resolveRequiredPermission = (): string | undefined => {
    if (kind === 'log') {
      if (logSourceType === 'theia_backend' || logSourceType === 'all') {
        return 'monitoring:system:read';
      }
      // Clear only when editing a log rule that leaves system log scope.
      return isEdit ? '' : undefined;
    }
    return editing?.required_permission;
  };

  const buildAnnotations = (): Record<string, string> => {
    const out: Record<string, string> = { ...(editing?.annotations ?? {}) };
    if (summaryAnnotation.trim()) {
      out.summary = summaryAnnotation.trim();
    } else {
      delete out.summary;
    }
    if (descriptionAnnotation.trim()) {
      out.description = descriptionAnnotation.trim();
    } else {
      delete out.description;
    }
    return out;
  };

  const isUnmodifiedBuiltinCondition = (): boolean => {
    if (!isBuiltin || !editing) return false;
    const prevThreshold = editing.condition.threshold ?? null;
    const prevResolve = editing.condition.resolve_threshold ?? null;
    const parsedThreshold =
      operator === 'present' ? { value: null, valid: true } : parseOptionalNumber(threshold);
    const parsedResolve =
      operator === 'present' || !supportsHysteresis(operator)
        ? { value: null, valid: true }
        : parseOptionalNumber(resolveThreshold);
    if (!parsedThreshold.valid || !parsedResolve.valid) {
      return false;
    }
    const prevSummary = (editing.annotations.summary ?? '').trim();
    const prevDescription = (editing.annotations.description ?? '').trim();
    return (
      prevThreshold === parsedThreshold.value &&
      prevResolve === parsedResolve.value &&
      prevSummary === summaryAnnotation.trim() &&
      prevDescription === descriptionAnnotation.trim()
    );
  };

  const handleTestRule = async () => {
    setFormError(null);
    setTestResult(null);

    if (isBuiltin && editing && isUnmodifiedBuiltinCondition()) {
      setTesting(true);
      try {
        const result = await testMonitoringAlertRuleById(editing.id);
        setTestResult(result);
      } catch (err: unknown) {
        setFormError(err instanceof Error ? err.message : 'Rule dry-run failed');
      } finally {
        setTesting(false);
      }
      return;
    }

    if (kind === 'metric' && !queryExpr.trim()) {
      setFormError('PromQL query expression is required for metric rules.');
      return;
    }

    const condResult = buildCondition();
    if (condResult.error || !condResult.condition) {
      setFormError(condResult.error ?? 'Invalid condition');
      return;
    }

    const requiredPermission = resolveRequiredPermission();
    const payload: TestAlertRuleInput = {
      ...(isEdit && editing ? { rule_id: editing.id } : {}),
      ...(name.trim() ? { name: name.trim() } : {}),
      kind,
      ...(datasourceId ? { datasource_id: datasourceId } : {}),
      query_expr: queryExpr.trim(),
      condition: condResult.condition,
      severity,
      ...(isEdit && editing && Object.keys(editing.labels).length > 0
        ? { labels: editing.labels }
        : {}),
      annotations: buildAnnotations(),
      ...(requiredPermission ? { required_permission: requiredPermission } : {}),
    };

    setTesting(true);
    try {
      const result = await testMonitoringAlertRuleDraft(payload);
      setTestResult(result);
    } catch (err: unknown) {
      setFormError(err instanceof Error ? err.message : 'Rule dry-run failed');
    } finally {
      setTesting(false);
    }
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    setFormError(null);

    const parsedEval = parseWholeNumber(evalIntervalSeconds, 15, 3600);
    if (parsedEval === null) {
      setFormError('Evaluation interval must be between 15 and 3600 seconds.');
      return;
    }
    const parsedFor = parseWholeNumber(forSeconds, 0, 86400);
    if (parsedFor === null) {
      setFormError('For duration must be between 0 and 86400 seconds.');
      return;
    }
    const parsedResolveFor = parseWholeNumber(resolveForSeconds, 0, 86400);
    if (parsedResolveFor === null) {
      setFormError('Resolve-for duration must be between 0 and 86400 seconds.');
      return;
    }
    const parsedRepeat = parseWholeNumber(repeatIntervalSeconds, 0, 604800);
    if (parsedRepeat === null) {
      setFormError('Repeat interval must be between 0 and 604800 seconds.');
      return;
    }

    const condResult = buildCondition();
    if (condResult.error || !condResult.condition) {
      setFormError(condResult.error ?? 'Invalid condition');
      return;
    }

    if (!isBuiltin) {
      if (!name.trim()) {
        setFormError('Rule name is required.');
        return;
      }
      if (kind === 'metric' && !queryExpr.trim()) {
        setFormError('PromQL query expression is required for metric rules.');
        return;
      }
    }

    const requiredPermission = resolveRequiredPermission();
    setSaving(true);
    try {
      if (isEdit && editing) {
        const updatePayload: UpdateAlertRuleInput = isBuiltin
          ? {
              enabled,
              severity,
              for_seconds: parsedFor,
              resolve_for_seconds: parsedResolveFor,
              repeat_interval_seconds: parsedRepeat,
              notify_on_resolve: notifyOnResolve,
              annotations: buildAnnotations(),
              channel_ids: channelIds,
              condition: {
                ...editing.condition,
                operator: editing.condition.operator,
                threshold: condResult.condition.threshold ?? null,
                resolve_threshold: condResult.condition.resolve_threshold ?? null,
              },
            }
          : {
              name: name.trim(),
              description: description.trim(),
              rule_group: ruleGroup.trim() || 'custom',
              kind,
              datasource_id: datasourceId,
              query_expr: queryExpr.trim(),
              condition: condResult.condition,
              eval_interval_seconds: parsedEval,
              for_seconds: parsedFor,
              resolve_for_seconds: parsedResolveFor,
              repeat_interval_seconds: parsedRepeat,
              severity,
              annotations: buildAnnotations(),
              channel_ids: channelIds,
              notify_on_resolve: notifyOnResolve,
              enabled,
              ...(requiredPermission !== undefined
                ? { required_permission: requiredPermission }
                : {}),
            };
        await updateMonitoringAlertRule(editing.id, updatePayload);
      } else {
        const createPayload: CreateAlertRuleInput = {
          name: name.trim(),
          description: description.trim(),
          rule_group: ruleGroup.trim() || 'custom',
          kind,
          ...(datasourceId ? { datasource_id: datasourceId } : {}),
          query_expr: queryExpr.trim(),
          condition: condResult.condition,
          eval_interval_seconds: parsedEval,
          for_seconds: parsedFor,
          resolve_for_seconds: parsedResolveFor,
          repeat_interval_seconds: parsedRepeat,
          severity,
          annotations: buildAnnotations(),
          channel_ids: channelIds,
          notify_on_resolve: notifyOnResolve,
          enabled,
          ...(requiredPermission ? { required_permission: requiredPermission } : {}),
        };
        await createMonitoringAlertRule(createPayload);
      }
      await onSaved();
      onClose();
    } catch (err: unknown) {
      setFormError(err instanceof Error ? err.message : 'Failed to save alert rule');
    } finally {
      setSaving(false);
    }
  };

  const operatorOptions = kind === 'metric' ? METRIC_OPERATORS : LOG_OPERATORS;
  const busy = saving || testing;

  return (
    <ModalDialog
      open={open}
      onClose={() => {
        if (!busy) onClose();
      }}
      titleId={titleId}
      closeDisabled={busy}
      panelClassName="w-full max-w-3xl max-h-[90vh] overflow-y-auto rounded-xl border border-outline-strong bg-surface p-5 shadow-panel outline-none"
    >
      <form onSubmit={(event) => void handleSubmit(event)} className="space-y-4">
        <div className="flex items-center justify-between gap-2 border-b border-outline pb-3">
          <div>
            <div className="flex items-center gap-2">
              <h2 id={titleId} className="text-sm font-semibold text-on-bg">
                {isEdit ? 'Edit Alert Rule' : 'New Alert Rule'}
              </h2>
              {isBuiltin && <Badge tone="primary">Built-in</Badge>}
            </div>
            <p className="mt-0.5 text-xs text-on-bg-secondary">
              Configure evaluation query, threshold hysteresis, timings, and notification routing.
            </p>
          </div>
          <IconButton
            variant="ghost"
            size="sm"
            aria-label="Close alert rule dialog"
            onClick={onClose}
            disabled={busy}
          >
            <MaterialIcon name="close" size={18} />
          </IconButton>
        </div>

        {isBuiltin && (
          <InlineNotice tone="info" title="Built-in preset">
            Identity, query expression, datasource, and operator are locked on built-in presets. You
            can tune enabled status, thresholds, hysteresis, timings, severity, annotations, and
            notification channels.
          </InlineNotice>
        )}

        {formError && (
          <InlineNotice tone="error" title="Validation error">
            {formError}
          </InlineNotice>
        )}

        {/* Identity */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <FormField label="Rule Name" htmlFor="ar-name" required className="sm:col-span-2">
            <Input
              id="ar-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              disabled={isBuiltin}
              placeholder="e.g. High Router CPU"
              required
              data-autofocus=""
            />
          </FormField>

          <FormField label="Rule Group" htmlFor="ar-group">
            <Input
              id="ar-group"
              mono
              value={ruleGroup}
              onChange={(event) => setRuleGroup(event.target.value)}
              disabled={isBuiltin}
              placeholder="custom"
            />
          </FormField>
        </div>

        <FormField label="Description" htmlFor="ar-description">
          <Input
            id="ar-description"
            value={description}
            onChange={(event) => setDescription(event.target.value)}
            disabled={isBuiltin}
            placeholder="Short operational context for responders"
          />
        </FormField>

        {/* Kind & Datasource */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FormField label="Rule Kind" htmlFor="ar-kind" required>
            <Select
              id="ar-kind"
              value={kind}
              onChange={(event) => handleKindChange(event.target.value as AlertRuleKind)}
              disabled={isBuiltin}
            >
              <option value="metric">Metric (PromQL)</option>
              <option value="log">Log (LogsQL / Loki)</option>
            </Select>
          </FormField>

          <FormField
            label="Datasource"
            htmlFor="ar-datasource"
            hint="Leave empty to use the bundled default backend."
          >
            <Select
              id="ar-datasource"
              value={datasourceId}
              onChange={(event) => setDatasourceId(event.target.value)}
              disabled={isBuiltin}
            >
              <option value="">Bundled default ({kind === 'metric' ? 'Metrics' : 'Logs'})</option>
              {hasUnknownDatasource && (
                <option value={datasourceId}>Datasource ({datasourceId})</option>
              )}
              {matchingDatasources.map((ds) => (
                <option key={ds.id} value={ds.id}>
                  {ds.name} ({ds.type})
                </option>
              ))}
            </Select>
          </FormField>
        </div>

        {/* Query */}
        <FormField
          label={kind === 'metric' ? 'PromQL Query Expression' : 'Log Query Expression'}
          htmlFor="ar-query"
          required={kind === 'metric'}
          hint={
            kind === 'metric'
              ? 'Instant query evaluated against VictoriaMetrics or Prometheus.'
              : 'Optional raw LogsQL/LogQL expression combined with structured log filters below.'
          }
        >
          <Textarea
            id="ar-query"
            mono
            rows={3}
            value={queryExpr}
            onChange={(event) => setQueryExpr(event.target.value)}
            disabled={isBuiltin}
            placeholder={
              kind === 'metric' ? 'theia_device_cpu_utilization_percent' : 'e.g. "BGP session down"'
            }
          />
        </FormField>

        {/* Log structured filters */}
        {kind === 'log' && (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/50 p-3">
            <div className="text-xs font-semibold text-on-bg">Log Matching Criteria</div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <FormField label="Log Window (s)" htmlFor="ar-log-window" hint="15 to 86400">
                <Input
                  id="ar-log-window"
                  type="number"
                  mono
                  min={15}
                  max={86400}
                  value={logWindowSeconds}
                  onChange={(event) => setLogWindowSeconds(event.target.value)}
                  disabled={isBuiltin}
                />
              </FormField>

              <FormField label="Source Type" htmlFor="ar-log-source">
                <Select
                  id="ar-log-source"
                  value={logSourceType}
                  onChange={(event) => setLogSourceType(event.target.value)}
                  disabled={isBuiltin}
                >
                  <option value="">Syslog (default)</option>
                  <option value="syslog">Syslog</option>
                  <option value="theia_backend">Theia Backend</option>
                  <option value="all">All sources</option>
                </Select>
              </FormField>

              <FormField label="Group By" htmlFor="ar-log-groupby">
                <Select
                  id="ar-log-groupby"
                  value={groupBy}
                  onChange={(event) => setGroupBy(event.target.value)}
                  disabled={isBuiltin}
                >
                  {GROUP_BY_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </Select>
              </FormField>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <FormField label="Topics (comma-separated)" htmlFor="ar-log-topics">
                <Input
                  id="ar-log-topics"
                  mono
                  value={logTopics}
                  onChange={(event) => setLogTopics(event.target.value)}
                  disabled={isBuiltin}
                  placeholder="bgp, ospf, interface"
                />
              </FormField>

              <FormField label="Message Pattern" htmlFor="ar-log-pattern">
                <Input
                  id="ar-log-pattern"
                  mono
                  value={logPattern}
                  onChange={(event) => setLogPattern(event.target.value)}
                  disabled={isBuiltin}
                  placeholder="link down"
                />
              </FormField>

              <FormField label="Device Filter" htmlFor="ar-log-device">
                <Select
                  id="ar-log-device"
                  value={logDeviceId}
                  onChange={(event) => setLogDeviceId(event.target.value)}
                  disabled={isBuiltin}
                >
                  <option value="">Any device</option>
                  {sortedDevices.map((device) => (
                    <option key={device.id} value={device.id}>
                      {device.hostname || device.ip}
                    </option>
                  ))}
                </Select>
              </FormField>
            </div>

            <div className="space-y-1.5">
              <span className="text-xs font-medium text-on-bg-secondary">Log Severities</span>
              <div className="flex flex-wrap gap-3">
                {LOG_SEVERITY_OPTIONS.map((sev) => (
                  <label
                    key={sev}
                    className="flex cursor-pointer items-center gap-1.5 text-xs text-on-bg"
                  >
                    <input
                      type="checkbox"
                      checked={logSeverities.includes(sev)}
                      disabled={isBuiltin}
                      onChange={() => toggleLogSeverity(sev)}
                      className="h-4 w-4 rounded border-outline accent-primary disabled:cursor-not-allowed disabled:opacity-55"
                    />
                    <span className="capitalize">{sev}</span>
                  </label>
                ))}
              </div>
            </div>
          </div>
        )}

        {/* Condition & Hysteresis */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <FormField label="Operator" htmlFor="ar-operator" required>
            <Select
              id="ar-operator"
              mono
              value={operator}
              onChange={(event) => setOperator(event.target.value as AlertConditionOperator)}
              disabled={isBuiltin}
            >
              {operatorOptions.map((op) => (
                <option key={op} value={op}>
                  {op}
                </option>
              ))}
            </Select>
          </FormField>

          <FormField
            label="Threshold"
            htmlFor="ar-threshold"
            required={operator !== 'present'}
            hint={operator === 'present' ? 'Not used with present operator.' : undefined}
          >
            <Input
              id="ar-threshold"
              type="number"
              step="any"
              mono
              value={threshold}
              onChange={(event) => setThreshold(event.target.value)}
              disabled={operator === 'present'}
            />
          </FormField>

          <FormField
            label="Resolve Threshold (Hysteresis)"
            htmlFor="ar-resolve-threshold"
            hint={
              supportsHysteresis(operator)
                ? 'Optional recovery threshold to avoid flapping.'
                : 'Available for >, >=, <, <=.'
            }
          >
            <Input
              id="ar-resolve-threshold"
              type="number"
              step="any"
              mono
              value={resolveThreshold}
              onChange={(event) => setResolveThreshold(event.target.value)}
              disabled={!supportsHysteresis(operator)}
              placeholder="Optional"
            />
          </FormField>
        </div>

        {/* Timings & Severity */}
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-5">
          <FormField label="Severity" htmlFor="ar-severity" required>
            <Select
              id="ar-severity"
              value={severity}
              onChange={(event) => setSeverity(event.target.value as AlertSeverity)}
            >
              <option value="critical">Critical</option>
              <option value="warning">Warning</option>
              <option value="info">Info</option>
            </Select>
          </FormField>

          <FormField label="Eval Interval (s)" htmlFor="ar-eval-interval">
            <Input
              id="ar-eval-interval"
              type="number"
              mono
              min={15}
              max={3600}
              value={evalIntervalSeconds}
              onChange={(event) => setEvalIntervalSeconds(event.target.value)}
              disabled={isBuiltin}
            />
          </FormField>

          <FormField label="For (s)" htmlFor="ar-for">
            <Input
              id="ar-for"
              type="number"
              mono
              min={0}
              max={86400}
              value={forSeconds}
              onChange={(event) => setForSeconds(event.target.value)}
            />
          </FormField>

          <FormField label="Resolve For (s)" htmlFor="ar-resolve-for">
            <Input
              id="ar-resolve-for"
              type="number"
              mono
              min={0}
              max={86400}
              value={resolveForSeconds}
              onChange={(event) => setResolveForSeconds(event.target.value)}
            />
          </FormField>

          <FormField label="Repeat (s)" htmlFor="ar-repeat">
            <Input
              id="ar-repeat"
              type="number"
              mono
              min={0}
              max={604800}
              value={repeatIntervalSeconds}
              onChange={(event) => setRepeatIntervalSeconds(event.target.value)}
            />
          </FormField>
        </div>

        {/* Annotations */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FormField
            label="Summary Annotation"
            htmlFor="ar-summary"
            hint="Supports {{ $labels.hostname }} and {{ $value }}."
          >
            <Input
              id="ar-summary"
              value={summaryAnnotation}
              onChange={(event) => setSummaryAnnotation(event.target.value)}
              placeholder="e.g. CPU above threshold on {{ $labels.hostname }}"
            />
          </FormField>

          <FormField label="Description Annotation" htmlFor="ar-ann-desc">
            <Input
              id="ar-ann-desc"
              value={descriptionAnnotation}
              onChange={(event) => setDescriptionAnnotation(event.target.value)}
              placeholder="Optional detailed guidance"
            />
          </FormField>
        </div>

        {/* Notification Channels */}
        <div className="space-y-2 rounded-lg border border-outline bg-surface-container/50 p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold text-on-bg">Notification Channels</span>
            {channelsRedacted && (
              <Badge tone="neutral">
                <MaterialIcon name="lock" size={12} />
                <span>Summary view</span>
              </Badge>
            )}
          </div>

          {channelsUnavailable ? (
            <div className="space-y-2">
              <p className="text-xs text-on-bg-secondary">
                Channel list is unavailable with your current permissions. Existing attached channel
                IDs are preserved read-only.
              </p>
              {channelIds.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  {channelIds.map((id) => (
                    <Badge key={id} tone="neutral" mono>
                      {id}
                    </Badge>
                  ))}
                </div>
              )}
            </div>
          ) : channels.length === 0 ? (
            <p className="text-xs text-on-bg-muted">
              No notification channels configured yet. Alerts will still appear in Active Incidents
              and History.
            </p>
          ) : (
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {channels.map((channel) => (
                <label
                  key={channel.id}
                  className="flex cursor-pointer items-center justify-between gap-2 rounded-md border border-outline bg-surface px-2.5 py-2 text-xs"
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <input
                      type="checkbox"
                      checked={channelIds.includes(channel.id)}
                      onChange={() => toggleChannelId(channel.id)}
                      className="h-4 w-4 rounded border-outline accent-primary"
                    />
                    <span className="truncate font-medium text-on-bg">{channel.name}</span>
                  </span>
                  <span className="flex shrink-0 items-center gap-1">
                    <Badge tone="neutral" mono>
                      {channel.type}
                    </Badge>
                    {!channel.enabled && <Badge tone="neutral">Disabled</Badge>}
                  </span>
                </label>
              ))}
            </div>
          )}

          {!channelsUnavailable && unknownAttachedChannelIds.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 pt-1 text-xs text-on-bg-muted">
              <span>Other attached IDs:</span>
              {unknownAttachedChannelIds.map((id) => (
                <Badge key={id} tone="neutral" mono>
                  {id}
                </Badge>
              ))}
            </div>
          )}
        </div>

        {/* Toggles */}
        <div className="flex flex-wrap items-center gap-5 border-t border-outline pt-3">
          <label
            htmlFor="ar-enabled"
            className="flex cursor-pointer items-center gap-2 text-xs font-medium text-on-bg"
          >
            <input
              id="ar-enabled"
              type="checkbox"
              checked={enabled}
              onChange={(event) => setEnabled(event.target.checked)}
              className="h-4 w-4 rounded border-outline accent-primary"
            />
            <span>Rule enabled</span>
          </label>

          <label
            htmlFor="ar-notify-resolve"
            className="flex cursor-pointer items-center gap-2 text-xs font-medium text-on-bg"
          >
            <input
              id="ar-notify-resolve"
              type="checkbox"
              checked={notifyOnResolve}
              onChange={(event) => setNotifyOnResolve(event.target.checked)}
              className="h-4 w-4 rounded border-outline accent-primary"
            />
            <span>Notify on resolve</span>
          </label>
        </div>

        {/* Inline Dry-Run Result */}
        {testResult && (
          <div className="space-y-2">
            <InlineNotice
              tone={testResult.ok ? (testResult.would_fire ? 'warning' : 'ok') : 'error'}
              title={
                !testResult.ok
                  ? 'Dry-run failed'
                  : testResult.would_fire
                    ? 'Dry-run matched breaching series'
                    : 'Dry-run completed (no breaches)'
              }
            >
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono theia-tabular">
                  {testResult.matching_count} / {testResult.total_series} matching
                </span>
                <span className="font-mono theia-tabular">{testResult.duration_ms} ms</span>
                {testResult.error && <span>{testResult.error}</span>}
              </div>
            </InlineNotice>

            {testResult.samples.length > 0 && (
              <div className="max-h-44 overflow-y-auto rounded-lg border border-outline bg-surface-container">
                <table className="w-full border-collapse text-left text-xs">
                  <thead>
                    <tr className="border-b border-outline text-[11px] font-medium text-on-bg-secondary">
                      <th className="px-3 py-1.5">State</th>
                      <th className="px-3 py-1.5">Target</th>
                      <th className="px-3 py-1.5 text-right">Value</th>
                      <th className="px-3 py-1.5">Summary</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-outline">
                    {testResult.samples.slice(0, 10).map((sample, idx) => {
                      const target =
                        sample.hostname ||
                        sample.labels.hostname ||
                        sample.labels.device_id ||
                        sample.labels.instance ||
                        'Series';
                      return (
                        <tr key={sample.fingerprint || `${target}-${idx}`}>
                          <td className="px-3 py-1.5 whitespace-nowrap">
                            <StatusBadge
                              status={sample.would_fire ? 'down' : 'ok'}
                              label={sample.would_fire ? 'Would Fire' : 'OK'}
                            />
                          </td>
                          <td className="px-3 py-1.5 font-mono text-on-bg theia-tabular whitespace-nowrap">
                            {target}
                          </td>
                          <td className="px-3 py-1.5 text-right font-mono text-on-bg theia-tabular whitespace-nowrap">
                            {formatSampleValue(sample.value)}
                          </td>
                          <td className="px-3 py-1.5 text-on-bg-secondary">
                            {sample.summary || '—'}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}

        {/* Footer */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-outline pt-3">
          <Button
            variant="secondary"
            size="sm"
            loading={testing}
            disabled={saving}
            leftIcon={<MaterialIcon name="sync" size={15} />}
            onClick={() => void handleTestRule()}
          >
            Test Rule
          </Button>

          <div className="flex items-center gap-2">
            <Button variant="ghost" size="sm" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" size="sm" loading={saving} disabled={testing}>
              {isEdit ? 'Save Rule' : 'Create Rule'}
            </Button>
          </div>
        </div>
      </form>
    </ModalDialog>
  );
}
