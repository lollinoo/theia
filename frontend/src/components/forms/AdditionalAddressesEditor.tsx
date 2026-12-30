/**
 * Shared additional device addresses editor primitive and stable error-key helpers.
 * Keys per-row validation errors by stable formId so row deletions never shift errors across rows.
 */
import { validateIPOrHostname } from '../../utils/validation';
import {
  createEmptyDeviceAddressFormRow,
  type DeviceAddressFormRow,
  type SecondaryDeviceAddressRole,
} from './deviceFormModels';
import { validateProbePorts } from './deviceFormSubmitters';

/** Returns a stable React render key for an additional device address row. */
export function getAdditionalAddressRowKey(address: DeviceAddressFormRow, index: number): string {
  return address.formId ?? `${address.address}-${address.role}-${address.label}-${index}`;
}

/** Returns the stable field-error map key for an additional address input. */
export function getAdditionalAddressFieldErrorKey(
  address: DeviceAddressFormRow,
  index: number,
): string {
  return address.formId ? `additionalAddress:${address.formId}` : `additionalAddress${index}`;
}

/** Returns the stable field-error map key for an additional address probe-ports input. */
export function getAdditionalAddressProbePortsFieldErrorKey(
  address: DeviceAddressFormRow,
  index: number,
): string {
  return address.formId
    ? `additionalAddressProbePorts:${address.formId}`
    : `additionalAddressProbePorts${index}`;
}

function normalizeLookupValue(value: string): string {
  return value.trim().toLowerCase();
}

/**
 * Validates additional address rows (syntax, duplicate detection against primary and sibling rows,
 * and optional per-row probe ports) keyed by each row's stable formId.
 */
export function validateAdditionalAddressRows(
  rows: DeviceAddressFormRow[],
  primaryAddress: string,
  options: { includeProbePorts?: boolean } = {},
): Record<string, string> {
  const { includeProbePorts = true } = options;
  const errors: Record<string, string> = {};
  const seen = new Set<string>();
  const primary = normalizeLookupValue(primaryAddress);
  if (primary) {
    seen.add(primary);
  }

  rows.forEach((address, index) => {
    if (includeProbePorts) {
      const probePortsErr = validateProbePorts(address.probePorts);
      if (probePortsErr) {
        errors[getAdditionalAddressProbePortsFieldErrorKey(address, index)] = probePortsErr;
      }
    }

    const trimmed = address.address.trim();
    if (trimmed === '') {
      return;
    }

    const addressErrorKey = getAdditionalAddressFieldErrorKey(address, index);
    const validationError = validateIPOrHostname(trimmed);
    if (validationError) {
      errors[addressErrorKey] = validationError;
      return;
    }

    const normalized = normalizeLookupValue(trimmed);
    if (seen.has(normalized)) {
      errors[addressErrorKey] = 'Duplicate device address';
      return;
    }
    seen.add(normalized);
  });

  return errors;
}

interface AdditionalAddressesEditorProps {
  addresses: DeviceAddressFormRow[];
  fieldErrors: Record<string, string>;
  disabled?: boolean;
  idPrefix: string;
  rowTestIdPrefix: string;
  validateAddressOnBlur?: boolean;
  onAddressesChange: (nextAddresses: DeviceAddressFormRow[]) => void;
  onFieldError: (field: string, err: string | null) => void;
}

/** Renders the shared AdditionalAddressesEditor primitive for physical device forms. */
export function AdditionalAddressesEditor({
  addresses,
  fieldErrors,
  disabled = false,
  idPrefix,
  rowTestIdPrefix,
  validateAddressOnBlur = false,
  onAddressesChange,
  onFieldError,
}: AdditionalAddressesEditorProps) {
  function addRow() {
    onAddressesChange([...addresses, createEmptyDeviceAddressFormRow()]);
  }

  function updateRow(index: number, update: Partial<DeviceAddressFormRow>) {
    onAddressesChange(
      addresses.map((address, addressIndex) =>
        addressIndex === index ? { ...address, ...update } : address,
      ),
    );
  }

  function removeRow(index: number) {
    const removed = addresses[index];
    if (removed) {
      onFieldError(getAdditionalAddressFieldErrorKey(removed, index), null);
      onFieldError(getAdditionalAddressProbePortsFieldErrorKey(removed, index), null);
    }
    onAddressesChange(addresses.filter((_address, addressIndex) => addressIndex !== index));
  }

  return (
    <div className="space-y-3 rounded-lg bg-surface-high p-3">
      <div className="flex items-center justify-between gap-3">
        <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
          Additional addresses
        </p>
        <button
          type="button"
          disabled={disabled}
          onClick={addRow}
          className="shrink-0 whitespace-nowrap rounded-md border border-outline bg-elevated px-2.5 py-1.5 text-xs font-medium text-on-bg-secondary transition-colors hover:border-outline-strong hover:text-on-bg disabled:cursor-not-allowed disabled:opacity-60"
        >
          Add address
        </button>
      </div>
      {addresses.map((address, index) => {
        const addressErrorKey = getAdditionalAddressFieldErrorKey(address, index);
        const probePortsErrorKey = getAdditionalAddressProbePortsFieldErrorKey(address, index);
        const addressError = fieldErrors[addressErrorKey];
        const probePortsError = fieldErrors[probePortsErrorKey];

        return (
          <div
            key={getAdditionalAddressRowKey(address, index)}
            data-testid={`${rowTestIdPrefix}-${index + 1}`}
            className="space-y-3 rounded-lg bg-elevated p-3"
          >
            <div className="space-y-1">
              <span className="text-xs text-on-bg-secondary">Address</span>
              <input
                id={`${idPrefix}-${index}`}
                aria-label={`Additional address ${index + 1}`}
                type="text"
                value={address.address}
                disabled={disabled}
                onChange={(e) => {
                  updateRow(index, { address: e.target.value });
                  onFieldError(addressErrorKey, null);
                }}
                onBlur={
                  validateAddressOnBlur
                    ? () => {
                        const trimmed = address.address.trim();
                        onFieldError(
                          addressErrorKey,
                          trimmed ? validateIPOrHostname(trimmed) : null,
                        );
                      }
                    : undefined
                }
                placeholder="192.0.2.10 or oob-router"
                className={`w-full rounded-lg border bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60${addressError ? ' border-status-down' : ' border-outline-subtle'}`}
              />
              {addressError && <p className="mt-1 text-xs text-status-down">{addressError}</p>}
            </div>
            <div className="space-y-2">
              <div className="space-y-1">
                <span className="text-xs text-on-bg-secondary">Role</span>
                <select
                  id={`${idPrefix}-role-${index}`}
                  aria-label={`Address role ${index + 1}`}
                  value={address.role}
                  disabled={disabled}
                  onChange={(e) =>
                    updateRow(index, {
                      role: e.target.value as SecondaryDeviceAddressRole,
                    })
                  }
                  className="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60"
                >
                  <option value="management">Management</option>
                  <option value="backup">Backup</option>
                  <option value="monitoring">Monitoring</option>
                  <option value="other">Other</option>
                </select>
              </div>
              <div className="space-y-1">
                <span className="text-xs text-on-bg-secondary">Label</span>
                <input
                  id={`${idPrefix}-label-${index}`}
                  aria-label={`Address label ${index + 1}`}
                  type="text"
                  value={address.label}
                  disabled={disabled}
                  onChange={(e) => updateRow(index, { label: e.target.value })}
                  placeholder="OOB"
                  className="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60"
                />
              </div>
              <div className="space-y-1">
                <span className="text-xs text-on-bg-secondary">Probe ports</span>
                <input
                  id={`${idPrefix}-probe-ports-${index}`}
                  aria-label={`Address probe ports ${index + 1}`}
                  type="text"
                  value={address.probePorts ?? ''}
                  disabled={disabled}
                  onChange={(e) => {
                    updateRow(index, { probePorts: e.target.value });
                    onFieldError(probePortsErrorKey, null);
                  }}
                  onBlur={() =>
                    onFieldError(probePortsErrorKey, validateProbePorts(address.probePorts))
                  }
                  placeholder="2222"
                  className={`w-full rounded-lg border bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60${probePortsError ? ' border-status-down' : ' border-outline-subtle'}`}
                />
                {probePortsError && (
                  <p className="mt-1 text-xs text-status-down">{probePortsError}</p>
                )}
              </div>
              <div className="flex justify-end">
                <button
                  type="button"
                  disabled={disabled}
                  onClick={() => removeRow(index)}
                  aria-label={`Remove address ${index + 1}`}
                  className="rounded-lg bg-surface px-3 py-2 text-xs font-medium text-on-bg-secondary transition-colors hover:text-on-bg disabled:cursor-not-allowed disabled:opacity-60"
                >
                  Remove
                </button>
              </div>
            </div>
          </div>
        );
      })}
    </div>
  );
}
