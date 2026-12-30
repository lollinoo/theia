/**
 * Shared form field styling helpers for settings sections, aligned with the Pine Spec Sheet controls.
 */
export const fieldLabelClass = 'text-xs font-medium text-on-bg-secondary';
const inputClass =
  'theia-input focus:border-primary focus:ring-2 focus:ring-focus-ring focus:outline-none';
const compactInputClass =
  'h-9 w-full rounded-md border border-outline bg-surface-container px-3 text-sm text-on-bg placeholder:text-on-bg-muted outline-none transition-colors duration-150 hover:border-outline-strong focus:border-primary focus:ring-2 focus:ring-focus-ring disabled:cursor-not-allowed disabled:opacity-55';
const invalidInputClass = 'border-status-down focus:border-status-down focus:ring-status-down/25';

/** Control class for the settings workflow. */
export function controlClass(hasError?: boolean, extra = ''): string {
  return `${inputClass}${hasError ? ` ${invalidInputClass}` : ''}${extra ? ` ${extra}` : ''}`;
}

/** Compacts control class for the settings workflow. */
export function compactControlClass(hasError?: boolean, extra = ''): string {
  return `${compactInputClass}${hasError ? ` ${invalidInputClass}` : ''}${extra ? ` ${extra}` : ''}`;
}
