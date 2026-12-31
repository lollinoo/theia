/**
 * Interactive variable bar for declarative monitoring dashboards.
 * Renders non-hidden topology, query (single & multi-select popover with All toggle),
 * datasource, custom, and textbox variables with chained DAG re-resolution via AbortController.
 */
import { useEffect, useMemo, useRef, useState } from 'react';
import type { DashboardVariable, DashboardVariableOption } from '../../../api/monitoringDashboards';
import { MaterialIcon } from '../../MaterialIcon';
import { Input, Select } from '../../ui';
import {
  ALL_VARIABLE_SENTINEL,
  type DashboardTimeContext,
  type DashboardVariableValues,
  isAllSentinel,
  isEmptyVariableValue,
  normalizeVariableSentinel,
  resolveDashboardVariables,
  type TopologyVariableContext,
} from './variableInterpolation';

export interface DashboardVariableBarProps {
  variables: DashboardVariable[];
  values: DashboardVariableValues;
  onChange: (name: string, value: string | string[]) => void;
  topologyCtx: TopologyVariableContext;
  timeCtx: DashboardTimeContext;
  refreshToken?: number;
}

interface MultiSelectPopoverProps {
  variable: DashboardVariable;
  label: string;
  options: DashboardVariableOption[];
  value: string | string[] | undefined;
  onChange: (value: string | string[]) => void;
}

function normalizeSelectedArray(
  value: string | string[] | undefined,
  includeAll?: boolean,
): string[] {
  if (Array.isArray(value)) {
    return value.filter((item) => item.length > 0).map(normalizeVariableSentinel);
  }
  if (typeof value === 'string' && value.length > 0) {
    return [normalizeVariableSentinel(value)];
  }
  return includeAll ? [ALL_VARIABLE_SENTINEL] : [];
}

function MultiSelectVariablePopover({
  variable,
  label,
  options,
  value,
  onChange,
}: MultiSelectPopoverProps) {
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState('');
  const containerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (event: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(event.target as Node)) {
        setOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [open]);

  const selected = normalizeSelectedArray(value, variable.include_all);
  const isAll =
    selected.some((v) => isAllSentinel(v)) ||
    (selected.length === 0 && Boolean(variable.include_all));

  const optionLabelByValue = useMemo(
    () => new Map(options.map((opt) => [opt.value, opt.label])),
    [options],
  );

  const summaryText = useMemo(() => {
    if (isAll) return 'All';
    if (selected.length === 0) return 'None';
    if (selected.length === 1) return optionLabelByValue.get(selected[0]) ?? selected[0];
    return `${selected.length} selected`;
  }, [isAll, optionLabelByValue, selected]);

  const filteredOptions = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return options;
    return options.filter(
      (opt) => opt.label.toLowerCase().includes(q) || opt.value.toLowerCase().includes(q),
    );
  }, [filter, options]);

  const handleToggleAll = () => {
    onChange(ALL_VARIABLE_SENTINEL);
  };

  const handleToggleOption = (optValue: string) => {
    const concrete = isAll ? [] : selected.filter((v) => !isAllSentinel(v));
    const exists = concrete.includes(optValue);
    const next = exists ? concrete.filter((v) => v !== optValue) : [...concrete, optValue];

    if (next.length === 0) {
      onChange(variable.include_all ? ALL_VARIABLE_SENTINEL : []);
      return;
    }
    onChange(next);
  };

  return (
    <div ref={containerRef} className="relative">
      <button
        type="button"
        aria-label={label}
        aria-expanded={open}
        aria-haspopup="listbox"
        onClick={() => setOpen((prev) => !prev)}
        className="inline-flex h-8 min-w-[132px] max-w-[240px] items-center justify-between gap-2 rounded-md border border-outline bg-surface-container px-2.5 text-xs font-medium text-on-bg transition-colors hover:border-outline-strong focus:border-primary focus:outline-none focus:ring-2 focus:ring-focus-ring"
      >
        <span className="truncate font-mono theia-tabular">{summaryText}</span>
        <MaterialIcon name={open ? 'expand_less' : 'expand_more'} size={15} />
      </button>

      {open && (
        <div
          role="listbox"
          aria-label={`${label} options`}
          aria-multiselectable="true"
          className="absolute left-0 top-full z-30 mt-1 flex w-64 flex-col rounded-lg border border-outline-strong bg-elevated p-2 shadow-floating"
        >
          {options.length > 8 && (
            <div className="relative mb-2">
              <span className="pointer-events-none absolute inset-y-0 left-2 flex items-center text-on-bg-muted">
                <MaterialIcon name="search" size={14} />
              </span>
              <Input
                aria-label={`Filter ${label}`}
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
                placeholder="Filter values…"
                className="h-7 pl-7 text-xs"
              />
            </div>
          )}

          <div className="flex max-h-56 flex-col gap-0.5 overflow-y-auto">
            {variable.include_all && (
              <button
                type="button"
                role="option"
                aria-selected={isAll}
                onClick={handleToggleAll}
                className={`flex items-center justify-between gap-2 rounded px-2 py-1.5 text-left text-xs transition-colors ${
                  isAll
                    ? 'bg-primary-soft text-primary'
                    : 'text-on-bg-secondary hover:bg-surface-container hover:text-on-bg'
                }`}
              >
                <span className="font-medium">All</span>
                {isAll && <MaterialIcon name="check" size={14} />}
              </button>
            )}

            {filteredOptions.length === 0 ? (
              <span className="px-2 py-2 text-xs text-on-bg-muted">No matching values</span>
            ) : (
              filteredOptions.map((opt) => {
                const checked = !isAll && selected.includes(opt.value);
                return (
                  <button
                    key={opt.value}
                    type="button"
                    role="option"
                    aria-selected={checked}
                    onClick={() => handleToggleOption(opt.value)}
                    className={`flex items-center justify-between gap-2 rounded px-2 py-1.5 text-left text-xs transition-colors ${
                      checked
                        ? 'bg-primary-soft text-primary'
                        : 'text-on-bg hover:bg-surface-container'
                    }`}
                  >
                    <span className="truncate font-mono theia-tabular">{opt.label}</span>
                    {checked && <MaterialIcon name="check" size={14} />}
                  </button>
                );
              })
            )}
          </div>
        </div>
      )}
    </div>
  );
}

/** Renders dashboard template variable controls and resolves chained variable options. */
export function DashboardVariableBar({
  variables,
  values,
  onChange,
  topologyCtx,
  timeCtx,
  refreshToken = 0,
}: DashboardVariableBarProps) {
  const [resolvedOptions, setResolvedOptions] = useState<Record<string, DashboardVariableOption[]>>(
    {},
  );
  const [resolving, setResolving] = useState(false);

  const visibleVariables = useMemo(
    () => variables.filter((variable) => !variable.hide),
    [variables],
  );

  // Serialize variable values and time bounds to trigger chained re-resolution predictably.
  const valuesKey = useMemo(() => JSON.stringify(values), [values]);
  const hasQueryVariables = useMemo(
    () => variables.some((variable) => variable.type === 'query'),
    [variables],
  );

  useEffect(() => {
    if (variables.length === 0) {
      setResolvedOptions({});
      return;
    }

    const controller = new AbortController();
    if (hasQueryVariables) {
      setResolving(true);
    }

    void resolveDashboardVariables(variables, values, topologyCtx, timeCtx, controller.signal)
      .then((options) => {
        if (controller.signal.aborted) return;
        setResolvedOptions(options);

        // Auto-commit default datasource UID or first valid option for non-include_all single-select
        // query/topology variables whenever current value is empty or invalidated by a parent change.
        for (const variable of variables) {
          if (variable.multi || variable.include_all) continue;
          const opts = options[variable.name] ?? [];
          if (opts.length === 0) continue;

          const currentRaw = values[variable.name];
          const currentScalar = Array.isArray(currentRaw) ? currentRaw[0] : currentRaw;
          const isEmpty = isEmptyVariableValue(currentRaw);
          const isInvalid =
            !isEmpty &&
            typeof currentScalar === 'string' &&
            !opts.some((opt) => opt.value === currentScalar);

          if (!isEmpty && !isInvalid) continue;

          if (variable.type === 'datasource') {
            const defaultDs = (topologyCtx.datasources ?? []).find(
              (ds) =>
                (!variable.datasource_kind || ds.kind === variable.datasource_kind) &&
                ds.is_default,
            );
            const preferred =
              defaultDs && opts.some((opt) => opt.value === defaultDs.uid)
                ? defaultDs.uid
                : opts[0].value;
            if (preferred !== currentScalar) {
              onChange(variable.name, preferred);
            }
          } else if (variable.type === 'query' || variable.type === 'topology') {
            if (opts[0].value !== currentScalar) {
              onChange(variable.name, opts[0].value);
            }
          }
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setResolving(false);
        }
      });

    return () => {
      controller.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    variables,
    valuesKey,
    topologyCtx.devices,
    topologyCtx.areas,
    topologyCtx.savedMaps,
    topologyCtx.datasources,
    timeCtx.startIso,
    timeCtx.endIso,
    timeCtx.stepSeconds,
    refreshToken,
  ]);

  if (visibleVariables.length === 0) {
    return null;
  }

  return (
    <div
      data-testid="dashboard-variable-bar"
      className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-outline bg-surface px-4 py-2.5"
    >
      <div className="flex items-center gap-1.5 text-xs font-medium text-on-bg-secondary">
        <MaterialIcon name="tune" size={15} />
        <span>Variables</span>
      </div>

      {visibleVariables.map((variable) => {
        const label = variable.label?.trim() || variable.name;
        const options = resolvedOptions[variable.name] ?? variable.options ?? [];
        const rawValue = values[variable.name];

        if (variable.type === 'textbox') {
          const textValue = typeof rawValue === 'string' ? rawValue : '';
          return (
            <label key={variable.name} className="flex items-center gap-1.5 text-xs">
              <span className="shrink-0 font-medium text-on-bg-secondary">{label}</span>
              <div className="relative flex items-center">
                <Input
                  aria-label={label}
                  mono
                  value={textValue}
                  onChange={(e) => onChange(variable.name, e.target.value)}
                  placeholder={`Filter ${label.toLowerCase()}…`}
                  className="h-8 w-40 pr-7 text-xs"
                />
                {textValue && (
                  <button
                    type="button"
                    aria-label={`Clear ${label}`}
                    onClick={() => onChange(variable.name, '')}
                    className="absolute right-1.5 text-on-bg-muted hover:text-on-bg"
                  >
                    <MaterialIcon name="close" size={14} />
                  </button>
                )}
              </div>
            </label>
          );
        }

        if (variable.multi) {
          return (
            <div key={variable.name} className="flex items-center gap-1.5 text-xs">
              <span className="shrink-0 font-medium text-on-bg-secondary">{label}</span>
              <MultiSelectVariablePopover
                variable={variable}
                label={label}
                options={options}
                value={rawValue}
                onChange={(next) => onChange(variable.name, next)}
              />
            </div>
          );
        }

        const rawSingle = Array.isArray(rawValue)
          ? (rawValue[0] ?? (variable.include_all ? ALL_VARIABLE_SENTINEL : ''))
          : (rawValue ?? (variable.include_all ? ALL_VARIABLE_SENTINEL : ''));
        const singleValue = isAllSentinel(rawSingle) ? ALL_VARIABLE_SENTINEL : rawSingle;

        const hasCurrentOption =
          isAllSentinel(singleValue) ||
          singleValue === '' ||
          options.some((opt) => opt.value === singleValue);

        return (
          <label key={variable.name} className="flex items-center gap-1.5 text-xs">
            <span className="shrink-0 font-medium text-on-bg-secondary">{label}</span>
            <Select
              aria-label={label}
              mono
              value={singleValue}
              onChange={(e) => onChange(variable.name, e.target.value)}
              className="h-8 w-auto min-w-[132px] max-w-[240px] py-0 text-xs"
            >
              {variable.include_all && <option value={ALL_VARIABLE_SENTINEL}>All</option>}
              {!variable.include_all && singleValue === '' && <option value="">Select…</option>}
              {!hasCurrentOption && <option value={singleValue}>{singleValue}</option>}
              {options.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </Select>
          </label>
        );
      })}

      {resolving && (
        <span role="status" className="font-mono text-[11px] text-on-bg-muted">
          Resolving variables…
        </span>
      )}
    </div>
  );
}
