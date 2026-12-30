/**
 * Defines settings section behavior for settings screens.
 * Keeps validation, saved-state display, and defaults close to the controls that use them.
 */
import { memo, type ReactNode } from 'react';

import { MaterialIcon } from '../MaterialIcon';

interface SettingsSectionProps {
  id: string;
  title: string;
  description: string;
  icon: string;
  accent?: 'primary' | 'secondary' | 'warning' | 'status-up';
  aside?: ReactNode;
  className?: string;
  children: ReactNode;
}

/** Renders the SettingsSection component within the settings workflow. */
export const SettingsSection = memo(function SettingsSection({
  id,
  title,
  description,
  icon,
  accent = 'primary',
  aside,
  className = '',
  children,
}: SettingsSectionProps) {
  const accentClass = {
    primary: 'border-primary-border bg-primary-soft text-primary',
    secondary: 'border-status-probing-border bg-status-probing-bg text-area-secondary',
    warning: 'border-status-warning-border bg-status-warning-bg text-warning',
    'status-up': 'border-status-ok-border bg-status-ok-bg text-status-up',
  }[accent];

  return (
    <section
      aria-labelledby={id}
      className={`flex h-[22rem] min-w-0 self-start flex-col rounded-xl border border-outline bg-surface p-5 ${className}`}
    >
      <div className="flex flex-wrap items-start justify-between gap-3 border-b border-outline pb-4">
        <div className="flex min-w-0 items-center gap-3">
          <span
            aria-hidden="true"
            className={`flex h-9 w-9 flex-none items-center justify-center rounded-md border ${accentClass}`}
          >
            <MaterialIcon name={icon} size={18} />
          </span>
          <div className="min-w-0">
            <h2 id={id} className="text-base font-semibold text-on-bg">
              {title}
            </h2>
            <p className="text-xs text-on-bg-secondary">{description}</p>
          </div>
        </div>
        {aside}
      </div>
      <div
        data-testid="settings-section-body"
        className="mt-4 min-h-0 min-w-0 flex-1 overflow-y-auto pr-1"
      >
        {children}
      </div>
    </section>
  );
});
