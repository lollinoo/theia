/**
 * Provides architectural Pine Spec Sheet layout primitives: Sheet, SheetHeader, SpecRow, and PageHeader.
 * Uses crisp 1px hairlines without decorative shadows or eyebrow labels above headings.
 */
import type { ReactNode } from 'react';

export interface SheetProps {
  padded?: boolean;
  className?: string;
  children: ReactNode;
}

/** Renders a hairline-bordered operational sheet surface (single-responsibility elevation: border only). */
export function Sheet({ padded = false, className = '', children }: SheetProps) {
  return (
    <section
      className={`rounded-xl border border-outline bg-surface ${padded ? 'p-4 sm:p-5' : ''} ${className}`.trim()}
    >
      {children}
    </section>
  );
}

export interface SheetHeaderProps {
  title: string;
  description?: string;
  actions?: ReactNode;
  className?: string;
}

/** Renders a ruled section header inside a Sheet or inspector drawer. */
export function SheetHeader({ title, description, actions, className = '' }: SheetHeaderProps) {
  return (
    <div
      className={`flex flex-wrap items-center justify-between gap-3 border-b border-outline px-4 py-3 ${className}`.trim()}
    >
      <div className="min-w-0">
        <h2 className="text-sm font-semibold tracking-tight text-on-bg">{title}</h2>
        {description && <p className="mt-0.5 text-xs text-on-bg-secondary">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

export interface SpecRowProps {
  label: string;
  value: ReactNode;
  mono?: boolean;
  className?: string;
}

/** Renders an aligned key-value specification row with tabular numeric formatting when requested. */
export function SpecRow({ label, value, mono = false, className = '' }: SpecRowProps) {
  return (
    <div
      className={`flex items-baseline justify-between gap-4 border-b border-outline/70 py-2 text-xs last:border-b-0 ${className}`.trim()}
    >
      <span className="shrink-0 text-on-bg-secondary">{label}</span>
      <span
        className={`min-w-0 text-right font-medium text-on-bg ${
          mono ? 'font-mono theia-tabular' : ''
        }`}
      >
        {value}
      </span>
    </div>
  );
}

export interface PageHeaderProps {
  title: string;
  description?: string;
  actions?: ReactNode;
  className?: string;
}

/** Renders a clean top-level view header with fixed Operate scale typography and right-aligned actions. */
export function PageHeader({ title, description, actions, className = '' }: PageHeaderProps) {
  return (
    <header
      className={`flex flex-wrap items-end justify-between gap-4 border-b border-outline pb-4 ${className}`.trim()}
    >
      <div className="min-w-0">
        <h1 className="text-2xl font-semibold tracking-[-0.02em] text-on-bg">{title}</h1>
        {description && <p className="mt-1 text-sm text-on-bg-secondary">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </header>
  );
}
