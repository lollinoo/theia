/**
 * Pure-React scroll-virtualized NOC Log Stream Table with Show time, Show labels,
 * Wrap lines, Sort order toggles, expandable structured details, Copy JSON/Message,
 * quick-filter actions, and Load older logs pagination.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { LogDirection, LogEntryDTO, LogSeverity } from '../../api/monitoringLogs';
import { MaterialIcon } from '../MaterialIcon';
import {
  Badge,
  type BadgeTone,
  Button,
  EmptyState,
  type OperationalGlyphStatus,
  Sheet,
  Skeleton,
  SpecRow,
  StatusGlyph,
} from '../ui';

export const VIRTUALIZE_LOG_THRESHOLD = 100;
const ESTIMATED_ROW_HEIGHT_PX = 34;
const VIRTUAL_OVERSCAN_ROWS = 15;

export interface LogStreamTableProps {
  entries: LogEntryDTO[];
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  liveTailActive: boolean;
  direction: LogDirection;
  onDirectionChange: (direction: LogDirection) => void;
  onLoadMore: () => void;
  onFilterDevice: (deviceId: string) => void;
  onFilterSourceIp: (ip: string) => void;
  onFilterTopic: (topic: string) => void;
}

const SEVERITY_META: Record<
  LogSeverity,
  { short: string; glyph: OperationalGlyphStatus; tone: BadgeTone | 'info' }
> = {
  critical: { short: 'CRIT', glyph: 'critical', tone: 'critical' },
  error: { short: 'ERR', glyph: 'down', tone: 'down' },
  warning: { short: 'WARN', glyph: 'warning', tone: 'warning' },
  info: { short: 'INFO', glyph: 'probing', tone: 'info' },
  debug: { short: 'DBG', glyph: 'unknown', tone: 'neutral' },
};

function entryBaseKey(entry: LogEntryDTO): string {
  return `${entry.timestamp}|${entry.stream_id ?? ''}|${entry.device_id ?? entry.source_ip ?? ''}|${entry.severity}|${entry.topic}|${entry.message}`;
}

/** Assigns stable row keys without mutable array indices, disambiguating exact duplicate lines. */
function buildStableRowKeys(entries: LogEntryDTO[]): string[] {
  const counts = new Map<string, number>();
  return entries.map((entry) => {
    const base = entryBaseKey(entry);
    const seen = counts.get(base) ?? 0;
    counts.set(base, seen + 1);
    return seen === 0 ? base : `${base}#${seen}`;
  });
}

function formatLogTimestamp(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  const pad = (n: number, len = 2) => String(n).padStart(len, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(
    date.getHours(),
  )}:${pad(date.getMinutes())}:${pad(date.getSeconds())}.${pad(date.getMilliseconds(), 3)}`;
}

/** Renders the virtualized NOC log stream table with inline inspection and quick-filter controls. */
export function LogStreamTable({
  entries,
  loading,
  loadingMore,
  hasMore,
  liveTailActive,
  direction,
  onDirectionChange,
  onLoadMore,
  onFilterDevice,
  onFilterSourceIp,
  onFilterTopic,
}: LogStreamTableProps) {
  const [showTime, setShowTime] = useState(true);
  const [showLabels, setShowLabels] = useState(true);
  const [wrapLines, setWrapLines] = useState(false);
  const [expandedKeys, setExpandedKeys] = useState<Set<string>>(() => new Set());
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(520);

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const copyTimerRef = useRef<number | null>(null);
  const hasEntries = entries.length > 0;

  const rowKeys = useMemo(() => buildStableRowKeys(entries), [entries]);

  // Prune expandedKeys whenever entries change so orphaned keys never disable virtualization.
  useEffect(() => {
    setExpandedKeys((prev) => {
      if (prev.size === 0) return prev;
      const valid = new Set(rowKeys);
      let changed = false;
      const next = new Set<string>();
      for (const key of prev) {
        if (valid.has(key)) {
          next.add(key);
        } else {
          changed = true;
        }
      }
      return changed ? next : prev;
    });
  }, [rowKeys]);

  // Attach ResizeObserver whenever the scroller mounts (transitions from empty to populated).
  useEffect(() => {
    if (!hasEntries) return;
    const el = scrollerRef.current;
    if (!el) return;
    setViewportHeight(el.clientHeight || 520);
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => {
      setViewportHeight(el.clientHeight || 520);
    });
    ro.observe(el);
    return () => {
      ro.disconnect();
    };
  }, [hasEntries]);

  const shouldVirtualize =
    entries.length >= VIRTUALIZE_LOG_THRESHOLD && !wrapLines && expandedKeys.size === 0;

  // Reset/clamp scrollTop when entries empty or shrink so virtualization never slices past the end.
  useEffect(() => {
    const el = scrollerRef.current;
    if (entries.length === 0) {
      if (el) {
        el.scrollTop = 0;
      }
      setScrollTop(0);
      return;
    }
    if (!el) {
      setScrollTop(0);
      return;
    }
    if (!shouldVirtualize) {
      setScrollTop(el.scrollTop);
      return;
    }
    const maxScroll = Math.max(0, entries.length * ESTIMATED_ROW_HEIGHT_PX - viewportHeight);
    const clampedTop = Math.min(el.scrollTop, maxScroll);
    if (el.scrollTop > maxScroll) {
      el.scrollTop = clampedTop;
    }
    setScrollTop(clampedTop);
  }, [entries.length, shouldVirtualize, viewportHeight]);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  const toggleExpand = useCallback((key: string) => {
    setExpandedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  }, []);

  const handleCopy = useCallback((id: string, text: string) => {
    if (typeof navigator === 'undefined' || !navigator.clipboard) {
      return;
    }
    void navigator.clipboard.writeText(text).then(() => {
      setCopiedId(id);
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
      copyTimerRef.current = window.setTimeout(() => {
        setCopiedId(null);
        copyTimerRef.current = null;
      }, 1600);
    });
  }, []);

  const { startIndex, endIndex, topSpacerPx, bottomSpacerPx } = useMemo(() => {
    if (!shouldVirtualize) {
      return {
        startIndex: 0,
        endIndex: entries.length,
        topSpacerPx: 0,
        bottomSpacerPx: 0,
      };
    }
    const visibleCount = Math.ceil(viewportHeight / ESTIMATED_ROW_HEIGHT_PX);
    const start = Math.max(
      0,
      Math.floor(scrollTop / ESTIMATED_ROW_HEIGHT_PX) - VIRTUAL_OVERSCAN_ROWS,
    );
    const end = Math.min(entries.length, start + visibleCount + VIRTUAL_OVERSCAN_ROWS * 2);
    return {
      startIndex: start,
      endIndex: end,
      topSpacerPx: start * ESTIMATED_ROW_HEIGHT_PX,
      bottomSpacerPx: Math.max(0, (entries.length - end) * ESTIMATED_ROW_HEIGHT_PX),
    };
  }, [entries.length, scrollTop, shouldVirtualize, viewportHeight]);

  const visibleSlice = useMemo(
    () => entries.slice(startIndex, endIndex),
    [endIndex, entries, startIndex],
  );

  const showJumpToLatest = liveTailActive && scrollTop > 120;

  return (
    <Sheet className="flex flex-col overflow-hidden">
      {/* Stream Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-outline bg-surface-container px-4 py-2.5">
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-sm font-semibold tracking-tight text-on-bg">Log Stream</h2>
          <span className="font-mono text-xs theia-tabular text-on-bg-secondary">
            {entries.length.toLocaleString()} {entries.length === 1 ? 'entry' : 'entries'}
          </span>
          {showJumpToLatest && (
            <Button
              variant="subtle"
              size="xs"
              onClick={() => {
                scrollerRef.current?.scrollTo({ top: 0, behavior: 'smooth' });
              }}
            >
              Jump to latest
            </Button>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-3 text-xs text-on-bg-secondary">
          <label className="inline-flex cursor-pointer items-center gap-1.5">
            <input
              type="checkbox"
              checked={showTime}
              onChange={(event) => setShowTime(event.target.checked)}
              className="h-3.5 w-3.5 rounded border-outline accent-primary"
            />
            <span>Show time</span>
          </label>

          <label className="inline-flex cursor-pointer items-center gap-1.5">
            <input
              type="checkbox"
              checked={showLabels}
              onChange={(event) => setShowLabels(event.target.checked)}
              className="h-3.5 w-3.5 rounded border-outline accent-primary"
            />
            <span>Show labels</span>
          </label>

          <label className="inline-flex cursor-pointer items-center gap-1.5">
            <input
              type="checkbox"
              checked={wrapLines}
              onChange={(event) => setWrapLines(event.target.checked)}
              className="h-3.5 w-3.5 rounded border-outline accent-primary"
            />
            <span>Wrap lines</span>
          </label>

          {!liveTailActive && (
            <Button
              variant="secondary"
              size="xs"
              onClick={() => onDirectionChange(direction === 'desc' ? 'asc' : 'desc')}
            >
              {direction === 'desc' ? 'Newest first' : 'Oldest first'}
            </Button>
          )}
        </div>
      </div>

      {/* Stream Body */}
      {loading && entries.length === 0 ? (
        <div key="stream-loading" className="space-y-2 p-4">
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-5/6" />
        </div>
      ) : entries.length === 0 ? (
        <div key="stream-empty" className="p-6">
          <EmptyState
            icon="description"
            title={liveTailActive ? 'Waiting for live logs' : 'No matching logs'}
            description={
              liveTailActive
                ? 'Live tail is connected. Matching syslog and system events will stream here as they arrive.'
                : 'Adjust your scope, severity, topic, regex filter, or time range and run the query again.'
            }
          />
        </div>
      ) : (
        <div
          key="stream-scroller"
          ref={scrollerRef}
          data-testid="log-stream-scroller"
          onScroll={(event) => setScrollTop(event.currentTarget.scrollTop)}
          className="max-h-[36rem] min-h-[16rem] overflow-y-auto"
        >
          {topSpacerPx > 0 && <div aria-hidden="true" style={{ height: `${topSpacerPx}px` }} />}

          <div role="list" aria-label="Log entries" className="divide-y divide-outline/60">
            {visibleSlice.map((entry, sliceIdx) => {
              const absoluteIdx = startIndex + sliceIdx;
              const rowKey = rowKeys[absoluteIdx] ?? entryBaseKey(entry);
              const isExpanded = expandedKeys.has(rowKey);
              const sevMeta = SEVERITY_META[entry.severity] ?? SEVERITY_META.info;
              const hostLabel =
                entry.hostname ||
                entry.source_ip ||
                (entry.source_type === 'theia_backend' ? 'theia-backend' : 'unknown');
              const topicList =
                entry.topics && entry.topics.length > 0
                  ? entry.topics
                  : entry.topic
                    ? [entry.topic]
                    : [];
              const visibleTopics = topicList.slice(0, 3);
              const extraTopicsCount = Math.max(0, topicList.length - visibleTopics.length);

              return (
                <div key={rowKey} role="listitem" className="bg-surface">
                  <div className="flex items-start gap-2 px-3 py-1.5 font-mono text-xs theia-tabular transition-colors hover:bg-surface-container">
                    <button
                      type="button"
                      aria-expanded={isExpanded}
                      aria-label={isExpanded ? 'Collapse log details' : 'Expand log details'}
                      onClick={() => toggleExpand(rowKey)}
                      className="mt-0.5 inline-flex h-5 w-5 shrink-0 items-center justify-center rounded text-on-bg-secondary hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                    >
                      <MaterialIcon name={isExpanded ? 'expand_less' : 'expand_more'} size={16} />
                    </button>

                    {showTime && (
                      <span className="shrink-0 pt-0.5 text-[11px] text-on-bg-muted">
                        {formatLogTimestamp(entry.timestamp)}
                      </span>
                    )}

                    {sevMeta.tone === 'info' ? (
                      <span className="mt-0.5 inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded border border-info-border bg-info-bg px-1.5 py-0.5 font-mono text-[11px] font-medium leading-tight theia-tabular text-info">
                        <StatusGlyph status={sevMeta.glyph} size={9} />
                        <span>{sevMeta.short}</span>
                      </span>
                    ) : (
                      <Badge tone={sevMeta.tone} mono className="mt-0.5 shrink-0">
                        <StatusGlyph status={sevMeta.glyph} size={9} />
                        <span>{sevMeta.short}</span>
                      </Badge>
                    )}

                    {showLabels && (
                      <button
                        type="button"
                        onClick={() => {
                          if (entry.device_id) {
                            onFilterDevice(entry.device_id);
                          } else if (entry.source_ip) {
                            onFilterSourceIp(entry.source_ip);
                          }
                        }}
                        title={entry.source_ip ? `${hostLabel} (${entry.source_ip})` : hostLabel}
                        className="mt-0.5 max-w-[11rem] shrink-0 truncate rounded px-1 text-left text-on-bg-secondary hover:bg-surface-container-high hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                      >
                        {hostLabel}
                      </button>
                    )}

                    {showLabels && visibleTopics.length > 0 && (
                      <span className="mt-0.5 flex shrink-0 items-center gap-1">
                        {visibleTopics.map((topic) => (
                          <button
                            key={topic}
                            type="button"
                            onClick={() => onFilterTopic(topic)}
                            className="focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                          >
                            <Badge tone="neutral" mono className="hover:border-outline-strong">
                              {topic}
                            </Badge>
                          </button>
                        ))}
                        {extraTopicsCount > 0 && (
                          <Badge tone="neutral" mono>
                            +{extraTopicsCount}
                          </Badge>
                        )}
                      </span>
                    )}

                    <span
                      className={`min-w-0 flex-1 pt-0.5 text-on-bg ${
                        wrapLines ? 'whitespace-pre-wrap break-all' : 'truncate'
                      }`}
                    >
                      {entry.message}
                    </span>
                  </div>

                  {isExpanded && (
                    <div className="border-t border-outline bg-surface-container px-4 py-3 text-xs">
                      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                        <span className="font-semibold text-on-bg">Structured Log Details</span>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Button
                            variant="secondary"
                            size="xs"
                            leftIcon={
                              <MaterialIcon
                                name={copiedId === `${rowKey}:json` ? 'check' : 'content_copy'}
                                size={14}
                              />
                            }
                            onClick={() =>
                              handleCopy(`${rowKey}:json`, JSON.stringify(entry, null, 2))
                            }
                          >
                            {copiedId === `${rowKey}:json` ? 'Copied JSON' : 'Copy JSON'}
                          </Button>
                          <Button
                            variant="secondary"
                            size="xs"
                            leftIcon={
                              <MaterialIcon
                                name={copiedId === `${rowKey}:msg` ? 'check' : 'content_copy'}
                                size={14}
                              />
                            }
                            onClick={() => handleCopy(`${rowKey}:msg`, entry.message)}
                          >
                            {copiedId === `${rowKey}:msg` ? 'Copied message' : 'Copy message'}
                          </Button>
                          {entry.device_id && (
                            <Button
                              variant="subtle"
                              size="xs"
                              onClick={() => onFilterDevice(entry.device_id!)}
                            >
                              Filter device
                            </Button>
                          )}
                          {!entry.device_id && entry.source_ip && (
                            <Button
                              variant="subtle"
                              size="xs"
                              onClick={() => onFilterSourceIp(entry.source_ip!)}
                            >
                              Filter IP
                            </Button>
                          )}
                          {entry.topic && (
                            <Button
                              variant="subtle"
                              size="xs"
                              onClick={() => onFilterTopic(entry.topic)}
                            >
                              Filter topic
                            </Button>
                          )}
                        </div>
                      </div>

                      <div className="grid grid-cols-1 gap-x-6 sm:grid-cols-2 lg:grid-cols-3">
                        <SpecRow label="Timestamp" value={entry.timestamp} mono />
                        <SpecRow label="Source Type" value={entry.source_type} mono />
                        <SpecRow label="Severity" value={entry.severity} mono />
                        <SpecRow label="Facility" value={entry.facility || '—'} mono />
                        <SpecRow label="Hostname" value={entry.hostname || '—'} mono />
                        <SpecRow label="Source IP" value={entry.source_ip || '—'} mono />
                        <SpecRow label="Device ID" value={entry.device_id || '—'} mono />
                        <SpecRow label="Vendor" value={entry.vendor || '—'} mono />
                        <SpecRow label="App Name" value={entry.app_name || '—'} mono />
                        <SpecRow label="Protocol" value={entry.protocol || '—'} mono />
                        <SpecRow
                          label="Topics"
                          value={topicList.length > 0 ? topicList.join(', ') : '—'}
                          mono
                        />
                        {entry.extra_fields &&
                          Object.entries(entry.extra_fields).map(([k, v]) => (
                            <SpecRow key={k} label={k} value={v} mono />
                          ))}
                      </div>

                      <pre className="mt-3 overflow-x-auto rounded-md border border-outline bg-surface p-3 font-mono text-xs theia-tabular whitespace-pre-wrap break-all text-on-bg">
                        {entry.message}
                      </pre>
                    </div>
                  )}
                </div>
              );
            })}
          </div>

          {bottomSpacerPx > 0 && (
            <div aria-hidden="true" style={{ height: `${bottomSpacerPx}px` }} />
          )}
        </div>
      )}

      {/* Pagination Footer */}
      {!liveTailActive && hasMore && (
        <div className="flex items-center justify-center border-t border-outline bg-surface-container px-4 py-2.5">
          <Button variant="secondary" size="sm" loading={loadingMore} onClick={onLoadMore}>
            {direction === 'desc' ? 'Load older logs' : 'Load newer logs'}
          </Button>
        </div>
      )}
    </Sheet>
  );
}
