/**
 * Shared area chip and dropdown multi-select primitive used across device add, edit, and bulk-edit forms.
 * Keeps chip rendering and area assignment rules consistent across panels.
 */
import type { Area } from '../../types/api';

interface AreaMultiSelectProps {
  areas: Area[];
  selectedAreaIds: string[];
  onChange: (nextAreaIds: string[]) => void;
  disabled?: boolean;
  label?: string;
  optional?: boolean;
  mixed?: boolean;
  hideWhenEmpty?: boolean;
  hideSelectWhenAllAssigned?: boolean;
  containerClassName?: string;
  selectClassName?: string;
}

const DEFAULT_SELECT_CLASS =
  'w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:opacity-50';

/** Renders the shared AreaMultiSelect primitive for device forms. */
export function AreaMultiSelect({
  areas,
  selectedAreaIds,
  onChange,
  disabled = false,
  label = 'Areas',
  optional = false,
  mixed = false,
  hideWhenEmpty = false,
  hideSelectWhenAllAssigned = false,
  containerClassName = 'space-y-1',
  selectClassName = DEFAULT_SELECT_CLASS,
}: AreaMultiSelectProps) {
  if (hideWhenEmpty && areas.length === 0) {
    return null;
  }

  const unassignedAreas = areas.filter((area) => !selectedAreaIds.includes(area.id));
  const showSelect = !hideSelectWhenAllAssigned || unassignedAreas.length > 0;

  return (
    <div className={containerClassName}>
      {mixed ? (
        <div className="flex items-center justify-between">
          <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
            {label}
          </p>
          <span className="text-xs text-on-bg-muted italic">Mixed</span>
        </div>
      ) : (
        <label className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
          {label}
          {optional && (
            <>
              {' '}
              <span className="text-on-bg-secondary/50">(optional)</span>
            </>
          )}
        </label>
      )}

      {selectedAreaIds.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {selectedAreaIds.map((id) => {
            const area = areas.find((candidate) => candidate.id === id);
            if (!area) return null;
            return (
              <span
                key={id}
                className="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-medium text-on-bg"
                style={{
                  backgroundColor: `${area.color}25`,
                  border: `1px solid ${area.color}60`,
                }}
              >
                <span
                  className="inline-block h-2 w-2 rounded-full"
                  style={{ backgroundColor: area.color }}
                />
                {area.name}
                <button
                  type="button"
                  disabled={disabled}
                  onClick={() => onChange(selectedAreaIds.filter((areaId) => areaId !== id))}
                  className="ml-0.5 text-on-bg-secondary hover:text-on-bg disabled:cursor-not-allowed disabled:opacity-60"
                >
                  <svg className="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path
                      strokeLinecap="round"
                      strokeLinejoin="round"
                      strokeWidth={2}
                      d="M6 18L18 6M6 6l12 12"
                    />
                  </svg>
                </button>
              </span>
            );
          })}
        </div>
      )}

      {showSelect && (
        <select
          value=""
          disabled={disabled || unassignedAreas.length === 0}
          onChange={(e) => {
            if (e.target.value) {
              onChange([...selectedAreaIds, e.target.value]);
            }
          }}
          className={selectClassName}
        >
          <option value="">
            {areas.length === 0
              ? 'No areas created'
              : unassignedAreas.length === 0
                ? 'All areas assigned'
                : selectedAreaIds.length === 0
                  ? 'Unassigned - select area...'
                  : 'Add another area...'}
          </option>
          {unassignedAreas.map((area) => (
            <option key={area.id} value={area.id}>
              {area.name}
            </option>
          ))}
        </select>
      )}
    </div>
  );
}
