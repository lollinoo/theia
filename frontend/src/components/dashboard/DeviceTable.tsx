/**
 * Defines device table behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ResolvedTheme } from '../../contexts/ThemeContext';
import type { Area, Device } from '../../types/api';
import type { MonitoringAccess, MonitoringDrilldownInput } from '../monitoring/drilldown';
import { DeviceRow } from './DeviceRow';
import type { RuntimeDeviceRow } from './runtimeDeviceRows';

type SortKey =
  | 'hostname'
  | 'ip'
  | 'status'
  | 'area'
  | 'hardware_model'
  | 'vendor'
  | 'uptime'
  | 'os_version';
type SortDir = 'asc' | 'desc';

interface DeviceTableProps {
  rows: RuntimeDeviceRow[];
  areaMap: Map<string, Area>;
  resolvedTheme: ResolvedTheme;
  onSSHCredentials: (device: Device) => void;
  onBackup: (device: Device) => void;
  onBackupHistory: (device: Device) => void;
  onViewConfig: (device: Device) => void;
  onDeletePermanently?: (device: Device) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

const textCollator = new Intl.Collator(undefined, { sensitivity: 'accent' });
const VIRTUALIZE_ROW_THRESHOLD = 150;
const ESTIMATED_ROW_HEIGHT_PX = 44;
const VIRTUAL_OVERSCAN_ROWS = 12;
const DEFAULT_VIEWPORT_HEIGHT_PX = 640;

const COLUMNS: readonly { key: SortKey; label: string; className?: string }[] = [
  { key: 'hostname', label: 'Name', className: 'min-w-[160px]' },
  { key: 'ip', label: 'IP Address' },
  { key: 'status', label: 'Status' },
  { key: 'area', label: 'Area' },
  { key: 'vendor', label: 'Vendor' },
  { key: 'hardware_model', label: 'Model' },
  { key: 'os_version', label: 'OS Version' },
  { key: 'uptime', label: 'Uptime' },
];

/** Renders the DeviceTable component within the operations dashboard. */
export function DeviceTable({
  rows,
  areaMap,
  resolvedTheme,
  onSSHCredentials,
  onBackup,
  onBackupHistory,
  onViewConfig,
  onDeletePermanently,
  onOpenMonitoring,
  monitoringAccess,
}: DeviceTableProps) {
  const [sortKey, setSortKey] = useState<SortKey>('hostname');
  const [sortDir, setSortDir] = useState<SortDir>('asc');
  const scrollContainerRef = useRef<HTMLDivElement | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(DEFAULT_VIEWPORT_HEIGHT_PX);

  const handleSort = (key: SortKey) => {
    if (sortKey === key) {
      setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'));
    } else {
      setSortKey(key);
      setSortDir('asc');
    }
  };

  const sorted = useMemo(() => {
    const dir = sortDir === 'asc' ? 1 : -1;
    return [...rows].sort((a, b) => {
      if (sortKey === 'uptime') {
        const cmp = (a.uptimeSecs ?? -1) - (b.uptimeSecs ?? -1);
        return cmp * dir;
      }
      let aVal: string;
      let bVal: string;
      switch (sortKey) {
        case 'area':
          aVal = a.areaSortName;
          bVal = b.areaSortName;
          break;
        case 'status':
          aVal = a.statusSortLabel;
          bVal = b.statusSortLabel;
          break;
        case 'os_version':
          aVal = a.osVersion;
          bVal = b.osVersion;
          break;
        case 'hostname':
          aVal = a.hostname;
          bVal = b.hostname;
          break;
        case 'ip':
          aVal = a.ip;
          bVal = b.ip;
          break;
        case 'vendor':
          aVal = a.vendor;
          bVal = b.vendor;
          break;
        case 'hardware_model':
          aVal = a.modelLabel;
          bVal = b.modelLabel;
          break;
      }
      return textCollator.compare(aVal, bVal) * dir;
    });
  }, [rows, sortDir, sortKey]);

  const { regularRows, virtualRowsWithIp, virtualRowsWithoutIp } = useMemo(() => {
    const regular: RuntimeDeviceRow[] = [];
    const withIp: RuntimeDeviceRow[] = [];
    const withoutIp: RuntimeDeviceRow[] = [];
    for (const row of sorted) {
      if (row.deviceType === 'virtual') {
        if (row.ip.trim() === '') {
          withoutIp.push(row);
        } else {
          withIp.push(row);
        }
      } else {
        regular.push(row);
      }
    }
    return {
      regularRows: regular,
      virtualRowsWithIp: withIp,
      virtualRowsWithoutIp: withoutIp,
    };
  }, [sorted]);

  const isVirtualized = regularRows.length > VIRTUALIZE_ROW_THRESHOLD;

  useEffect(() => {
    if (!isVirtualized) {
      setScrollTop(0);
      return;
    }
    const container = scrollContainerRef.current;
    if (!container) {
      return;
    }
    setScrollTop(container.scrollTop);
    const updateViewportHeight = () => {
      if (container.clientHeight > 0) {
        setViewportHeight(container.clientHeight);
      }
    };
    updateViewportHeight();
    if (typeof ResizeObserver === 'undefined') {
      return;
    }
    const observer = new ResizeObserver(updateViewportHeight);
    observer.observe(container);
    return () => {
      observer.disconnect();
    };
  }, [isVirtualized]);

  useEffect(() => {
    if (!isVirtualized) {
      return;
    }
    const container = scrollContainerRef.current;
    if (container && container.scrollTop !== scrollTop) {
      setScrollTop(container.scrollTop);
    }
  }, [isVirtualized, regularRows.length, scrollTop]);

  const handleScroll = useCallback(() => {
    const container = scrollContainerRef.current;
    if (!container) return;
    setScrollTop(container.scrollTop);
    if (container.clientHeight > 0) {
      setViewportHeight(container.clientHeight);
    }
  }, []);

  let visibleRegularRows = regularRows;
  let topSpacerHeight = 0;
  let bottomSpacerHeight = 0;

  if (isVirtualized) {
    const visibleCount = Math.max(1, Math.ceil(viewportHeight / ESTIMATED_ROW_HEIGHT_PX));
    const maxStart = Math.max(0, regularRows.length - visibleCount);
    const rawStart = Math.floor(scrollTop / ESTIMATED_ROW_HEIGHT_PX) - VIRTUAL_OVERSCAN_ROWS;
    const startIndex = Math.max(0, Math.min(rawStart, maxStart));
    const endIndex = Math.min(
      regularRows.length,
      startIndex + visibleCount + VIRTUAL_OVERSCAN_ROWS * 2,
    );
    visibleRegularRows = regularRows.slice(startIndex, endIndex);
    topSpacerHeight = startIndex * ESTIMATED_ROW_HEIGHT_PX;
    bottomSpacerHeight = Math.max(0, regularRows.length - endIndex) * ESTIMATED_ROW_HEIGHT_PX;
  }

  const renderDeviceRow = (row: RuntimeDeviceRow) => (
    <DeviceRow
      key={row.id}
      row={row}
      areaMap={areaMap}
      resolvedTheme={resolvedTheme}
      onSSHCredentials={onSSHCredentials}
      onBackup={onBackup}
      onBackupHistory={onBackupHistory}
      onViewConfig={onViewConfig}
      onDeletePermanently={onDeletePermanently}
      onOpenMonitoring={onOpenMonitoring}
      monitoringAccess={monitoringAccess}
    />
  );

  return (
    <div
      ref={scrollContainerRef}
      onScroll={isVirtualized ? handleScroll : undefined}
      className={
        isVirtualized
          ? 'overflow-x-auto overflow-y-auto max-h-[calc(100vh-12rem)]'
          : 'overflow-x-auto'
      }
    >
      <table className="min-w-[900px] w-full text-xs">
        <thead className="sticky top-0 z-10 border-b border-outline bg-surface-container">
          <tr className="text-left text-on-bg-secondary">
            {COLUMNS.map((col) => (
              <th
                key={col.key}
                aria-sort={
                  sortKey === col.key ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'
                }
                className={`p-0 text-[11px] font-semibold tracking-wide cursor-pointer whitespace-nowrap ${col.className ?? ''}`}
              >
                <button
                  type="button"
                  className="inline-flex w-full items-center px-3 py-2.5 text-left cursor-pointer select-none transition-colors hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring rounded"
                  onClick={() => handleSort(col.key)}
                >
                  {col.label}
                  {sortKey === col.key && (
                    <svg
                      width={12}
                      height={12}
                      viewBox="0 0 12 12"
                      fill="none"
                      aria-hidden="true"
                      className="ml-1 shrink-0 text-primary"
                    >
                      <path
                        d={
                          sortDir === 'asc'
                            ? 'M6 9.5V2.5M3 5.5L6 2.5L9 5.5'
                            : 'M6 2.5V9.5M3 6.5L6 9.5L9 6.5'
                        }
                        stroke="currentColor"
                        strokeWidth="1.5"
                        strokeLinecap="round"
                        strokeLinejoin="round"
                      />
                    </svg>
                  )}
                </button>
              </th>
            ))}
            <th className="px-3 py-2.5 text-[11px] font-semibold tracking-wide text-right">
              Actions
            </th>
          </tr>
        </thead>
        <tbody>
          {topSpacerHeight > 0 && (
            <tr data-testid="device-table-top-spacer">
              <td
                colSpan={COLUMNS.length + 1}
                style={{ height: `${topSpacerHeight}px`, padding: 0 }}
              />
            </tr>
          )}
          {visibleRegularRows.map(renderDeviceRow)}
          {bottomSpacerHeight > 0 && (
            <tr data-testid="device-table-bottom-spacer">
              <td
                colSpan={COLUMNS.length + 1}
                style={{ height: `${bottomSpacerHeight}px`, padding: 0 }}
              />
            </tr>
          )}
          {virtualRowsWithIp.length > 0 && (
            <tr className="border-y border-outline/70 bg-surface-high/40">
              <td colSpan={COLUMNS.length + 1} className="px-3 py-2">
                <div className="flex items-center justify-between gap-3 text-[11px] uppercase tracking-[0.16em] text-on-bg-secondary">
                  <span>Virtual nodes with IP</span>
                  <span className="font-mono">{virtualRowsWithIp.length}</span>
                </div>
              </td>
            </tr>
          )}
          {virtualRowsWithIp.map(renderDeviceRow)}
          {virtualRowsWithoutIp.length > 0 && (
            <tr className="border-y border-outline/70 bg-surface-high/40">
              <td colSpan={COLUMNS.length + 1} className="px-3 py-2">
                <div className="flex items-center justify-between gap-3 text-[11px] uppercase tracking-[0.16em] text-on-bg-secondary">
                  <span>Virtual nodes without IP</span>
                  <span className="font-mono">{virtualRowsWithoutIp.length}</span>
                </div>
              </td>
            </tr>
          )}
          {virtualRowsWithoutIp.map(renderDeviceRow)}
        </tbody>
      </table>
    </div>
  );
}
