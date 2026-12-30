/**
 * Renders interface stats panel UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { memo, useEffect, useMemo, useState } from 'react';
import type {
  DeviceInterfacePanelModel,
  InterfaceSectionModel,
  LinkInterfacePanelModel,
} from './panelModels';

const INTERFACES_PAGE_SIZE = 100;

interface InterfaceStatsSectionProps {
  section: InterfaceSectionModel;
}

const InterfaceStatsSection = memo(function InterfaceStatsSection({
  section,
}: InterfaceStatsSectionProps) {
  const metricsUnavailable = section.metricsUnavailableMessage !== null;

  return (
    <div
      className={`space-y-3 rounded-lg border p-3.5 transition-colors duration-150 ${
        metricsUnavailable
          ? 'border-status-down-border bg-status-down-bg'
          : 'border-outline bg-surface-container'
      }`}
    >
      <div>
        <p className="text-[11px] font-medium text-on-bg-secondary">Device</p>
        <p className="mt-0.5 text-sm font-semibold text-on-bg">{section.deviceLabel}</p>
        {section.metricsUnavailableMessage && (
          <p className="mt-1 text-xs font-medium text-status-down">
            {section.metricsUnavailableMessage}
          </p>
        )}
      </div>

      <div className="border-t border-outline/70 pt-2.5">
        <p className="text-[11px] font-medium text-on-bg-secondary">Interface</p>
        <p className="mt-0.5 font-mono text-xs font-semibold text-on-bg">{section.ifName}</p>
        {section.interfaceDescription && (
          <p className="mt-0.5 text-xs text-on-bg-secondary">{section.interfaceDescription}</p>
        )}
      </div>

      <div className="grid grid-cols-2 gap-3 border-t border-outline/70 pt-2.5">
        {section.speedLabel && (
          <div>
            <p className="text-[11px] font-medium text-on-bg-secondary">Speed</p>
            <p className="mt-0.5 font-mono text-xs font-semibold theia-tabular text-on-bg">
              {section.speedLabel}
            </p>
          </div>
        )}
        {section.statusLabel && (
          <div>
            <p className="text-[11px] font-medium text-on-bg-secondary">Status</p>
            <p
              className={`mt-0.5 text-xs font-semibold ${section.statusTone === 'up' ? 'text-status-up' : section.statusTone === 'down' ? 'text-status-down' : 'text-on-bg-secondary'}`}
            >
              {section.statusLabel}
            </p>
          </div>
        )}
      </div>

      <div className="grid grid-cols-2 gap-3 border-t border-outline/70 pt-2.5">
        <div>
          <p className="text-[11px] font-medium text-on-bg-secondary">TX</p>
          <p
            className={`mt-0.5 font-mono text-xs font-semibold theia-tabular ${metricsUnavailable ? 'text-status-down/70' : 'text-on-bg'}`}
          >
            {section.txLabel}
          </p>
        </div>
        <div>
          <p className="text-[11px] font-medium text-on-bg-secondary">RX</p>
          <p
            className={`mt-0.5 font-mono text-xs font-semibold theia-tabular ${metricsUnavailable ? 'text-status-down/70' : 'text-on-bg'}`}
          >
            {section.rxLabel}
          </p>
        </div>
      </div>

      {section.utilizationPct !== null && (
        <div className="border-t border-outline/70 pt-2.5">
          <div className="flex items-center justify-between">
            <p className="text-[11px] font-medium text-on-bg-secondary">Utilization</p>
            <p
              className="font-mono text-xs font-semibold theia-tabular"
              style={{ color: section.utilizationColor }}
            >
              {section.utilizationPct}%
            </p>
          </div>
          <div className="mt-1.5 h-1.5 w-full rounded-full bg-surface">
            <div
              className="h-1.5 rounded-full transition-[width] duration-300"
              style={{
                width: `${Math.min(section.utilizationPct, 100)}%`,
                backgroundColor: section.utilizationColor,
              }}
            />
          </div>
        </div>
      )}
    </div>
  );
});

interface InterfaceStatsPanelProps {
  model: LinkInterfacePanelModel;
}

function negotiationToneClass(tone: LinkInterfacePanelModel['negotiation']['tone']): string {
  switch (tone) {
    case 'matched':
    case 'up':
      return 'border-status-ok-border bg-status-ok-bg text-status-up';
    case 'critical':
      return 'border-status-down-border bg-status-down-bg text-status-down';
    case 'warning':
      return 'border-status-warning-border bg-status-warning-bg text-warning';
    case 'mismatch':
    case 'partial':
      return 'border-status-probing-border bg-status-probing-bg text-status-probing';
    default:
      return 'border-outline-subtle bg-surface-high text-on-bg';
  }
}

/** Renders the InterfaceStatsPanel component within the UI component boundary. */
export function InterfaceStatsPanel({ model }: InterfaceStatsPanelProps) {
  return (
    <div className="space-y-3 p-4">
      <div
        className={`rounded-xl border px-4 py-3 transition-colors duration-200 ${negotiationToneClass(model.negotiation.tone)}`}
      >
        <div className="flex items-start justify-between gap-3">
          <div>
            <p className="text-[12px] font-medium uppercase text-on-bg-secondary">
              Autonegotiation
            </p>
            <p className="mt-1 text-sm font-semibold">{model.negotiation.summaryLabel}</p>
            <p className="mt-1 text-xs text-on-bg-secondary">{model.negotiation.detailLabel}</p>
          </div>
        </div>

        <div className="mt-3 grid grid-cols-2 gap-3 border-t border-outline-subtle/70 pt-3">
          <div>
            <p className="text-[12px] font-medium uppercase text-on-bg-secondary">Source</p>
            <p className="mt-0.5 font-mono text-[11px] font-semibold text-on-bg">
              {model.negotiation.sourceLabel}
            </p>
          </div>
          <div>
            <p className="text-[12px] font-medium uppercase text-on-bg-secondary">Target</p>
            <p className="mt-0.5 font-mono text-[11px] font-semibold text-on-bg">
              {model.negotiation.targetLabel}
            </p>
          </div>
        </div>
      </div>
      <InterfaceStatsSection section={model.source} />
      <InterfaceStatsSection section={model.target} />
    </div>
  );
}

interface DeviceInterfaceStatsPanelProps {
  model: DeviceInterfacePanelModel;
  onRefresh?: () => void;
}

/** Renders the DeviceInterfaceStatsPanel component within the UI component boundary. */
export function DeviceInterfaceStatsPanel({ model, onRefresh }: DeviceInterfaceStatsPanelProps) {
  const [searchQuery, setSearchQuery] = useState('');
  const [page, setPage] = useState(1);

  useEffect(() => {
    setSearchQuery('');
    setPage(1);
  }, [model.deviceId]);

  const isLargeList = model.sections.length > INTERFACES_PAGE_SIZE;
  const filteredSections = useMemo(() => {
    const trimmed = searchQuery.trim().toLowerCase();
    if (!isLargeList || !trimmed) {
      return model.sections;
    }
    return model.sections.filter(
      (section) =>
        section.ifName.toLowerCase().includes(trimmed) ||
        (section.interfaceDescription?.toLowerCase().includes(trimmed) ?? false),
    );
  }, [isLargeList, model.sections, searchQuery]);

  const totalPages = Math.max(1, Math.ceil(filteredSections.length / INTERFACES_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const startIndex = (safePage - 1) * INTERFACES_PAGE_SIZE;
  const visibleSections = isLargeList
    ? filteredSections.slice(startIndex, startIndex + INTERFACES_PAGE_SIZE)
    : filteredSections;

  if (model.loadingInterfaces) {
    return <div className="p-4 text-sm text-on-bg-secondary">Loading interface details...</div>;
  }

  if (!model.loadingInterfaces && model.sections.length === 0) {
    return (
      <div className="p-4 text-sm text-on-bg-secondary">
        No interfaces discovered for this device.
      </div>
    );
  }

  const endIndex = startIndex + visibleSections.length;

  return (
    <div className="space-y-3 p-4">
      {(onRefresh || isLargeList) && (
        <div className="space-y-2">
          <div className="flex items-center justify-between gap-2">
            {isLargeList ? (
              <input
                type="search"
                value={searchQuery}
                onChange={(event) => {
                  setSearchQuery(event.target.value);
                  setPage(1);
                }}
                aria-label="Filter interfaces"
                placeholder="Filter interfaces..."
                className="min-w-0 flex-1 rounded-md border border-outline-subtle bg-bg px-2.5 py-1.5 text-xs text-on-bg placeholder-on-bg-muted outline-none focus:border-primary"
              />
            ) : (
              <span className="text-xs text-on-bg-secondary">
                {model.sections.length} {model.sections.length === 1 ? 'interface' : 'interfaces'}
              </span>
            )}
            {onRefresh && (
              <button
                type="button"
                onClick={onRefresh}
                className="shrink-0 rounded-md border border-outline-subtle bg-surface-high px-2 py-1 text-xs text-on-bg-secondary transition-colors hover:bg-elevated hover:text-on-bg"
              >
                Refresh
              </button>
            )}
          </div>
          {isLargeList && (
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-on-bg-secondary">
              <span>
                {filteredSections.length === 0
                  ? 'No matching interfaces'
                  : `Showing ${startIndex + 1}–${endIndex} of ${filteredSections.length} interfaces`}
              </span>
              {totalPages > 1 && (
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    disabled={safePage <= 1}
                    onClick={() => setPage(safePage - 1)}
                    className="rounded-md border border-outline-subtle bg-surface-high px-2 py-1 text-xs text-on-bg transition-colors hover:bg-elevated disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    Previous
                  </button>
                  <span className="tabular-nums">
                    Page {safePage} of {totalPages}
                  </span>
                  <button
                    type="button"
                    disabled={safePage >= totalPages}
                    onClick={() => setPage(safePage + 1)}
                    className="rounded-md border border-outline-subtle bg-surface-high px-2 py-1 text-xs text-on-bg transition-colors hover:bg-elevated disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    Next
                  </button>
                </div>
              )}
            </div>
          )}
        </div>
      )}
      {visibleSections.map((section) => (
        <InterfaceStatsSection key={section.ifName} section={section} />
      ))}
    </div>
  );
}
