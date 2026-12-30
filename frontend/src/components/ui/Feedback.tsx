/**
 * Provides standardized operational feedback primitives: InlineNotice, EmptyState, and Skeleton.
 * Uses color-blind-safe geometric glyphs and subset-verified Material Symbols icons.
 */
import type { ReactNode } from 'react';
import { MaterialIcon } from '../MaterialIcon';
import { type OperationalGlyphStatus, StatusGlyph } from './Badge';

export type NoticeTone = 'info' | 'ok' | 'warning' | 'error';

const NOTICE_STYLES: Record<
  NoticeTone,
  { box: string; glyph: OperationalGlyphStatus; color: string }
> = {
  info: {
    box: 'border-info-border bg-info-bg text-on-bg',
    glyph: 'probing',
    color: 'text-info',
  },
  ok: {
    box: 'border-status-ok-border bg-status-ok-bg text-on-bg',
    glyph: 'ok',
    color: 'text-status-up',
  },
  warning: {
    box: 'border-status-warning-border bg-status-warning-bg text-on-bg',
    glyph: 'warning',
    color: 'text-warning',
  },
  error: {
    box: 'border-status-down-border bg-status-down-bg text-on-bg',
    glyph: 'down',
    color: 'text-status-down',
  },
};

export interface InlineNoticeProps {
  tone?: NoticeTone;
  title?: string;
  action?: ReactNode;
  className?: string;
  children: ReactNode;
}

/** Renders an accessible hairline banner for status messages, warnings, and actionable errors. */
export function InlineNotice({
  tone = 'info',
  title,
  action,
  className = '',
  children,
}: InlineNoticeProps) {
  const style = NOTICE_STYLES[tone];
  const role = tone === 'error' || tone === 'warning' ? 'alert' : 'status';

  return (
    <div
      role={role}
      className={`flex flex-wrap items-start justify-between gap-3 rounded-lg border px-3.5 py-2.5 text-sm ${style.box} ${className}`.trim()}
    >
      <div className="flex min-w-0 flex-1 items-start gap-2.5">
        <span className={`mt-1 shrink-0 ${style.color}`}>
          <StatusGlyph status={style.glyph} size={12} />
        </span>
        <div className="min-w-0 flex-1">
          {title && <p className="text-xs font-semibold text-on-bg">{title}</p>}
          <div className="text-xs leading-relaxed text-on-bg-secondary">{children}</div>
        </div>
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </div>
  );
}

export interface EmptyStateProps {
  icon?: string;
  title: string;
  description: string;
  action?: ReactNode;
  className?: string;
}

/** Renders a structured empty state that explains why a view is empty and how to proceed. */
export function EmptyState({
  icon = 'hub',
  title,
  description,
  action,
  className = '',
}: EmptyStateProps) {
  return (
    <div
      className={`flex flex-col items-center justify-center rounded-xl border border-dashed border-outline bg-surface-container/50 px-6 py-10 text-center ${className}`.trim()}
    >
      <span className="flex h-10 w-10 items-center justify-center rounded-lg border border-outline bg-surface text-on-bg-secondary">
        <MaterialIcon name={icon} size={20} />
      </span>
      <h3 className="mt-3 text-sm font-semibold text-on-bg">{title}</h3>
      <p className="mt-1 max-w-md text-xs leading-relaxed text-on-bg-secondary">{description}</p>
      {action && (
        <div className="mt-4 flex flex-wrap items-center justify-center gap-2">{action}</div>
      )}
    </div>
  );
}

export interface SkeletonProps {
  className?: string;
}

/** Renders a reduced-motion-safe placeholder skeleton block for loading regions. */
export function Skeleton({ className = '' }: SkeletonProps) {
  return (
    <div
      aria-hidden="true"
      className={`animate-pulse rounded-md bg-surface-container-high motion-reduce:animate-none ${className}`.trim()}
    />
  );
}
