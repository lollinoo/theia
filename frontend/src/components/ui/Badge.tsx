/**
 * Provides color-blind-safe status glyphs, auditable ruled status stamps, and operational badges.
 * Never relies on color hue alone: every network/lifecycle state pairs color with a distinct geometric shape.
 */
import type { CSSProperties, ReactNode } from 'react';

export type BadgeTone = 'neutral' | 'primary' | 'ok' | 'warning' | 'probing' | 'critical' | 'down';

export type OperationalGlyphStatus =
  | 'up'
  | 'ok'
  | 'active'
  | 'warning'
  | 'degraded'
  | 'probing'
  | 'critical'
  | 'down'
  | 'revoked'
  | 'expired'
  | 'unknown'
  | 'polling_disabled'
  | 'unmonitored';

const TONE_CLASSES: Record<BadgeTone, string> = {
  neutral: 'border-outline bg-surface-container text-on-bg-secondary',
  primary: 'border-primary-border bg-primary-soft text-primary',
  ok: 'border-status-ok-border bg-status-ok-bg text-status-up',
  warning: 'border-status-warning-border bg-status-warning-bg text-warning',
  probing: 'border-status-probing-border bg-status-probing-bg text-status-probing',
  critical: 'border-status-critical-border bg-status-critical-bg text-status-critical',
  down: 'border-status-down-border bg-status-down-bg text-status-down',
};

export interface BadgeProps {
  tone?: BadgeTone;
  mono?: boolean;
  className?: string;
  style?: CSSProperties;
  children: ReactNode;
}

/** Renders a hairline-ruled badge or auditable status stamp. */
export function Badge({
  tone = 'neutral',
  mono = false,
  className = '',
  style,
  children,
}: BadgeProps) {
  return (
    <span
      style={style}
      className={`inline-flex items-center gap-1.5 rounded border px-1.5 py-0.5 text-[11px] font-medium leading-tight whitespace-nowrap ${
        mono ? 'font-mono theia-tabular' : ''
      } ${TONE_CLASSES[tone]} ${className}`.trim()}
    >
      {children}
    </span>
  );
}

/** Maps operational states to semantic badge tones. */
export function toneForOperationalStatus(status: OperationalGlyphStatus): BadgeTone {
  switch (status) {
    case 'up':
    case 'ok':
    case 'active':
      return 'ok';
    case 'warning':
    case 'degraded':
    case 'expired':
      return 'warning';
    case 'probing':
      return 'probing';
    case 'critical':
      return 'critical';
    case 'down':
    case 'revoked':
      return 'down';
    default:
      return 'neutral';
  }
}

export interface StatusGlyphProps {
  status: OperationalGlyphStatus;
  size?: number;
  className?: string;
}

/**
 * Renders a geometric SVG shape encoding operational state independently of color hue:
 * - up/ok/active: filled circle
 * - warning/degraded/expired: filled triangle
 * - probing: filled diamond
 * - critical: filled square with inner bar
 * - down/revoked: octagon with cross
 * - unknown/unmonitored/polling_disabled: outlined ring
 */
export function StatusGlyph({ status, size = 10, className = '' }: StatusGlyphProps) {
  switch (status) {
    case 'up':
    case 'ok':
    case 'active':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 12 12"
          aria-hidden="true"
          data-testid="status-glyph"
          data-status={status}
          className={`shrink-0 ${className}`.trim()}
        >
          <circle cx="6" cy="6" r="4.5" fill="currentColor" />
        </svg>
      );
    case 'warning':
    case 'degraded':
    case 'expired':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 12 12"
          aria-hidden="true"
          data-testid="status-glyph"
          data-status={status}
          className={`shrink-0 ${className}`.trim()}
        >
          <polygon points="6,1.2 11,10.2 1,10.2" fill="currentColor" />
        </svg>
      );
    case 'probing':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 12 12"
          aria-hidden="true"
          data-testid="status-glyph"
          data-status={status}
          className={`shrink-0 ${className}`.trim()}
        >
          <polygon points="6,1 11,6 6,11 1,6" fill="currentColor" />
        </svg>
      );
    case 'critical':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 12 12"
          aria-hidden="true"
          data-testid="status-glyph"
          data-status={status}
          className={`shrink-0 ${className}`.trim()}
        >
          <rect x="1.5" y="1.5" width="9" height="9" rx="1.5" fill="currentColor" />
          <path
            d="M6 3.5V6.6M6 8.4V8.6"
            stroke="var(--theia-surface)"
            strokeWidth="1.4"
            strokeLinecap="round"
          />
        </svg>
      );
    case 'down':
    case 'revoked':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 12 12"
          aria-hidden="true"
          data-testid="status-glyph"
          data-status={status}
          className={`shrink-0 ${className}`.trim()}
        >
          <polygon
            points="3.7,1 8.3,1 11,3.7 11,8.3 8.3,11 3.7,11 1,8.3 1,3.7"
            fill="currentColor"
          />
          <path
            d="M4.2 4.2L7.8 7.8M7.8 4.2L4.2 7.8"
            stroke="var(--theia-surface)"
            strokeWidth="1.4"
            strokeLinecap="round"
          />
        </svg>
      );
    default:
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 12 12"
          aria-hidden="true"
          data-testid="status-glyph"
          data-status={status}
          className={`shrink-0 ${className}`.trim()}
        >
          <circle cx="6" cy="6" r="4" fill="none" stroke="currentColor" strokeWidth="1.8" />
        </svg>
      );
  }
}

export interface StatusBadgeProps {
  status: OperationalGlyphStatus;
  label: string;
  mono?: boolean;
  className?: string;
}

/** Combines a color-blind-safe geometric glyph with an auditable status label. */
export function StatusBadge({ status, label, mono = false, className = '' }: StatusBadgeProps) {
  return (
    <Badge tone={toneForOperationalStatus(status)} mono={mono} className={className}>
      <StatusGlyph status={status} size={10} />
      <span>{label}</span>
    </Badge>
  );
}

export interface AreaTagProps {
  name: string;
  color: string;
  className?: string;
}

/** Renders an explicit operational Area territory marker pairing color swatch with label. */
export function AreaTag({ name, color, className = '' }: AreaTagProps) {
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded border border-outline bg-surface-container px-2 py-0.5 text-[11px] font-medium text-on-bg ${className}`.trim()}
    >
      <span
        aria-hidden="true"
        className="h-2 w-2 shrink-0 rounded-[2px]"
        style={{ backgroundColor: color }}
      />
      <span className="truncate">{name}</span>
    </span>
  );
}
