/**
 * Shared vendor selector primitive used across device add, edit, and bulk-edit forms.
 * Keeps vendor options and help copy consistent across panels.
 */

interface VendorSelectProps {
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
  optional?: boolean;
  mixed?: boolean;
  emptyOptionLabel?: string;
  showHelpText?: boolean;
  helpTextClassName?: string;
  containerClassName?: string;
  selectClassName?: string;
}

const DEFAULT_SELECT_CLASS =
  'w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60';

/** Renders the shared VendorSelect primitive for device forms. */
export function VendorSelect({
  value,
  onChange,
  disabled = false,
  optional = false,
  mixed = false,
  emptyOptionLabel = '— Select vendor —',
  showHelpText = true,
  helpTextClassName = 'text-xs text-on-bg-secondary',
  containerClassName = 'space-y-1',
  selectClassName = DEFAULT_SELECT_CLASS,
}: VendorSelectProps) {
  return (
    <div className={containerClassName}>
      {mixed ? (
        <div className="flex items-center justify-between">
          <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
            Vendor
          </p>
          <span className="text-xs text-on-bg-muted italic">Mixed</span>
        </div>
      ) : (
        <label className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
          Vendor
          {optional && (
            <>
              {' '}
              <span className="text-on-bg-secondary/50">(optional)</span>
            </>
          )}
        </label>
      )}
      <select
        value={value}
        disabled={disabled}
        onChange={(e) => onChange(e.target.value)}
        className={selectClassName}
      >
        <option value="">{emptyOptionLabel}</option>
        <option value="mikrotik">MikroTik</option>
      </select>
      {showHelpText && (
        <p className={helpTextClassName}>
          Vendor tag determines backup commands and metric queries.
        </p>
      )}
    </div>
  );
}
