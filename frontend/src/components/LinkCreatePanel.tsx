/**
 * Renders link create panel UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { useEffect, useMemo, useRef, useState } from 'react';
import { createLink, fetchDeviceInterfaces } from '../api/client';
import { ServerError, ValidationError } from '../api/errors';
import type { Device, InterfaceInfo } from '../types/api';
import { InterfaceSelect } from './LinkInterfaceSelect';

interface LinkCreatePanelProps {
  devices: Device[];
  onCreated: () => void;
  onClose: () => void;
  onRefreshDevices?: () => Promise<void>;
  initialSourceDeviceId?: string;
  initialTargetDeviceId?: string;
}

function deviceLabel(d: Device): string {
  const name = d.tags?.display_name || d.sys_name;
  if (!d.ip) return name || '(unnamed)';
  return name ? `${d.ip} — ${name}` : d.ip;
}

function SearchableDeviceSelect({
  devices,
  value,
  onChange,
  placeholder,
}: {
  devices: Device[];
  value: string;
  onChange: (id: string) => void;
  placeholder: string;
}) {
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const containerRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  const selectedDevice = devices.find((d) => d.id === value);

  const filtered = useMemo(() => {
    if (!search.trim()) return devices;
    const q = search.toLowerCase();
    return devices.filter((d) => {
      const label = deviceLabel(d).toLowerCase();
      return label.includes(q) || d.ip.includes(q);
    });
  }, [devices, search]);

  useEffect(() => {
    function handleClickOutside(e: MouseEvent) {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    }
    document.addEventListener('mousedown', handleClickOutside);
    return () => document.removeEventListener('mousedown', handleClickOutside);
  }, []);

  useEffect(() => {
    if (open) {
      inputRef.current?.focus();
    }
  }, [open]);

  return (
    <div ref={containerRef} className="relative">
      <button
        type="button"
        onClick={() => {
          setOpen((prev) => !prev);
          setSearch('');
        }}
        className="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-left text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none"
      >
        {selectedDevice ? (
          <span>
            {selectedDevice.ip ? (
              <>
                <span className="font-mono">{selectedDevice.ip}</span>
                {(selectedDevice.tags?.display_name || selectedDevice.sys_name) && (
                  <span className="ml-2 text-on-bg-secondary">
                    — {selectedDevice.tags?.display_name || selectedDevice.sys_name}
                  </span>
                )}
              </>
            ) : (
              <span>
                {selectedDevice.tags?.display_name || selectedDevice.sys_name || '(unnamed)'}
              </span>
            )}
          </span>
        ) : (
          <span className="text-on-bg-muted">{placeholder}</span>
        )}
      </button>
      {open && (
        <div className="absolute z-50 mt-1 w-full rounded-lg border border-outline-subtle bg-elevated shadow-lg">
          <div className="p-2">
            <input
              ref={inputRef}
              type="text"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search by IP or name..."
              className="w-full rounded-md border border-outline-subtle bg-bg px-2.5 py-1.5 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none"
            />
          </div>
          <div className="max-h-48 overflow-y-auto">
            {filtered.length === 0 ? (
              <div className="px-3 py-2 text-xs text-on-bg-secondary">No devices found</div>
            ) : (
              filtered.map((d) => (
                <button
                  key={d.id}
                  type="button"
                  onClick={() => {
                    onChange(d.id);
                    setOpen(false);
                    setSearch('');
                  }}
                  className={`w-full px-3 py-2 text-left text-sm hover:bg-surface ${d.id === value ? 'bg-primary/10 text-primary' : 'text-on-bg'}`}
                >
                  {d.ip ? (
                    <>
                      <span className="font-mono">{d.ip}</span>
                      {(d.tags?.display_name || d.sys_name) && (
                        <span className="ml-2 text-on-bg-secondary">
                          — {d.tags?.display_name || d.sys_name}
                        </span>
                      )}
                    </>
                  ) : (
                    <span>{d.tags?.display_name || d.sys_name || '(unnamed)'}</span>
                  )}
                </button>
              ))
            )}
          </div>
        </div>
      )}
    </div>
  );
}

/** Renders the LinkCreatePanel component within the UI component boundary. */
export function LinkCreatePanel({
  devices,
  onCreated,
  onClose,
  onRefreshDevices,
  initialSourceDeviceId,
  initialTargetDeviceId,
}: LinkCreatePanelProps) {
  const [sourceDeviceId, setSourceDeviceId] = useState(initialSourceDeviceId ?? '');
  const [targetDeviceId, setTargetDeviceId] = useState(initialTargetDeviceId ?? '');
  const [sourceIfName, setSourceIfName] = useState('');
  const [targetIfName, setTargetIfName] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshNonce, setRefreshNonce] = useState(0);

  const mountedRef = useRef(true);
  const submitInFlightRef = useRef(false);
  const refreshInFlightRef = useRef(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const sourceDevice = devices.find((d) => d.id === sourceDeviceId);
  const targetDevice = devices.find((d) => d.id === targetDeviceId);

  const sourceIsVirtual = sourceDevice?.device_type === 'virtual';
  const targetIsVirtual = targetDevice?.device_type === 'virtual';
  const bothVirtual = sourceIsVirtual && targetIsVirtual;

  const [sourceInterfaces, setSourceInterfaces] = useState<InterfaceInfo[]>([]);
  const [targetInterfaces, setTargetInterfaces] = useState<InterfaceInfo[]>([]);
  const [sourceLoading, setSourceLoading] = useState(false);
  const [targetLoading, setTargetLoading] = useState(false);
  const [sourceError, setSourceError] = useState<string | null>(null);
  const [targetError, setTargetError] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    let stale = false;
    setSourceInterfaces([]);
    setSourceError(null);
    if (!sourceDeviceId || sourceIsVirtual) {
      setSourceIfName('');
      setSourceLoading(false);
      return () => {
        stale = true;
        controller.abort();
      };
    }
    setSourceLoading(true);
    fetchDeviceInterfaces(sourceDeviceId, controller.signal)
      .then((ifaces) => {
        if (stale || controller.signal.aborted) return;
        setSourceInterfaces(ifaces);
        setSourceIfName((prev) => (ifaces.some((i) => i.if_name === prev) ? prev : ''));
      })
      .catch((err) => {
        if (stale || controller.signal.aborted) return;
        setSourceInterfaces([]);
        setSourceError(err instanceof Error ? err.message : 'Failed to load source ports.');
      })
      .finally(() => {
        if (!stale && !controller.signal.aborted) setSourceLoading(false);
      });
    return () => {
      stale = true;
      controller.abort();
    };
  }, [sourceDeviceId, sourceIsVirtual, refreshNonce]);

  useEffect(() => {
    const controller = new AbortController();
    let stale = false;
    setTargetInterfaces([]);
    setTargetError(null);
    if (!targetDeviceId || targetIsVirtual) {
      setTargetIfName('');
      setTargetLoading(false);
      return () => {
        stale = true;
        controller.abort();
      };
    }
    setTargetLoading(true);
    fetchDeviceInterfaces(targetDeviceId, controller.signal)
      .then((ifaces) => {
        if (stale || controller.signal.aborted) return;
        setTargetInterfaces(ifaces);
        setTargetIfName((prev) => (ifaces.some((i) => i.if_name === prev) ? prev : ''));
      })
      .catch((err) => {
        if (stale || controller.signal.aborted) return;
        setTargetInterfaces([]);
        setTargetError(err instanceof Error ? err.message : 'Failed to load target ports.');
      })
      .finally(() => {
        if (!stale && !controller.signal.aborted) setTargetLoading(false);
      });
    return () => {
      stale = true;
      controller.abort();
    };
  }, [targetDeviceId, targetIsVirtual, refreshNonce]);

  function handleSourceDeviceChange(id: string) {
    setSourceDeviceId(id);
    setSourceIfName('');
  }

  function handleTargetDeviceChange(id: string) {
    setTargetDeviceId(id);
    setTargetIfName('');
  }

  async function handleRefresh() {
    if (!onRefreshDevices || refreshInFlightRef.current) return;
    refreshInFlightRef.current = true;
    setRefreshing(true);
    setError(null);
    setRefreshNonce((nonce) => nonce + 1);
    try {
      await onRefreshDevices();
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Failed to refresh devices.');
      }
    } finally {
      refreshInFlightRef.current = false;
      if (mountedRef.current) {
        setRefreshing(false);
      }
    }
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (submitInFlightRef.current || submitting) return;
    const effectiveSourceIfName = sourceIsVirtual ? '' : sourceIfName;
    const effectiveTargetIfName = targetIsVirtual ? '' : targetIfName;

    if (!sourceDeviceId || !targetDeviceId) {
      setError('Please select source and target device.');
      return;
    }
    if (bothVirtual) {
      setError('At least one device must be physical.');
      return;
    }
    if (!sourceIsVirtual && !effectiveSourceIfName) {
      setError('Please select a port for the source device.');
      return;
    }
    if (!targetIsVirtual && !effectiveTargetIfName) {
      setError('Please select a port for the target device.');
      return;
    }
    if (
      !sourceIsVirtual &&
      !targetIsVirtual &&
      sourceDeviceId === targetDeviceId &&
      sourceIfName === targetIfName
    ) {
      setError('Source and target port cannot be the same.');
      return;
    }
    submitInFlightRef.current = true;
    setSubmitting(true);
    setError(null);
    try {
      await createLink({
        source_device_id: sourceDeviceId,
        source_if_name: effectiveSourceIfName,
        target_device_id: targetDeviceId,
        target_if_name: effectiveTargetIfName,
      });
      if (!mountedRef.current) return;
      onCreated();
    } catch (err) {
      if (!mountedRef.current) return;
      if (err instanceof ServerError) {
        setError(
          err.correlationId
            ? `Something went wrong (ref: ${err.correlationId})`
            : 'Something went wrong',
        );
      } else if (err instanceof ValidationError) {
        setError(err.message);
      } else {
        setError(err instanceof Error ? err.message : 'Failed to create link.');
      }
    } finally {
      submitInFlightRef.current = false;
      if (mountedRef.current) {
        setSubmitting(false);
      }
    }
  }

  return (
    <form
      onSubmit={(e) => {
        void handleSubmit(e);
      }}
      className="space-y-5 p-4 transition-colors duration-200"
    >
      {/* Refresh button */}
      {onRefreshDevices && (
        <div className="flex justify-end">
          <button
            type="button"
            onClick={() => {
              void handleRefresh();
            }}
            disabled={refreshing}
            className="flex items-center gap-1.5 rounded-lg bg-surface-high px-2.5 py-1.5 text-xs text-on-bg-secondary transition-colors hover:bg-elevated hover:text-on-bg disabled:opacity-50"
            title="Refresh devices & interfaces"
          >
            <svg
              viewBox="0 0 16 16"
              className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`}
              fill="none"
              stroke="currentColor"
              strokeWidth="1.5"
            >
              <path d="M14 8A6 6 0 1 1 8 2" strokeLinecap="round" />
              <path d="M8 0l2.5 2L8 4" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
            {refreshing ? 'Refreshing...' : 'Refresh'}
          </button>
        </div>
      )}

      {/* Source device */}
      <div className="space-y-3">
        <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">Source</p>
        <div className="space-y-1.5">
          <label className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
            Device
          </label>
          <SearchableDeviceSelect
            devices={devices}
            value={sourceDeviceId}
            onChange={handleSourceDeviceChange}
            placeholder="Select device..."
          />
        </div>
        {sourceIsVirtual ? (
          <p className="rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-xs italic text-on-bg-secondary">
            (virtual node — no interface)
          </p>
        ) : (
          <InterfaceSelect
            label="Port"
            interfaces={sourceInterfaces}
            value={sourceIfName}
            onChange={setSourceIfName}
            loading={sourceLoading}
            error={sourceError}
            placeholder={
              sourceDeviceId
                ? sourceInterfaces.length === 0
                  ? 'No ports available yet'
                  : 'Select port...'
                : 'Select a device first'
            }
          />
        )}
      </div>

      <div className="my-4" />

      {/* Target device */}
      <div className="space-y-3">
        <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">Target</p>
        <div className="space-y-1.5">
          <label className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
            Device
          </label>
          <SearchableDeviceSelect
            devices={devices}
            value={targetDeviceId}
            onChange={handleTargetDeviceChange}
            placeholder="Select device..."
          />
        </div>
        {targetIsVirtual ? (
          <p className="rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-xs italic text-on-bg-secondary">
            (virtual node — no interface)
          </p>
        ) : (
          <InterfaceSelect
            label="Port"
            interfaces={targetInterfaces}
            value={targetIfName}
            onChange={setTargetIfName}
            loading={targetLoading}
            error={targetError}
            placeholder={
              targetDeviceId
                ? targetInterfaces.length === 0
                  ? 'No ports available yet'
                  : 'Select port...'
                : 'Select a device first'
            }
          />
        )}
      </div>

      {bothVirtual && (
        <p className="rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down">
          At least one device must be physical
        </p>
      )}

      {error && (
        <p className="rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down">
          {error}
        </p>
      )}

      <div className="flex gap-2">
        <button
          type="button"
          onClick={onClose}
          className="flex-1 rounded-lg bg-surface-high px-4 py-2 text-sm font-medium text-on-bg transition-colors hover:bg-elevated"
        >
          Cancel
        </button>
        <button
          type="submit"
          disabled={
            submitting ||
            sourceLoading ||
            targetLoading ||
            !sourceDeviceId ||
            !targetDeviceId ||
            bothVirtual ||
            (!sourceIsVirtual && !sourceIfName) ||
            (!targetIsVirtual && !targetIfName)
          }
          className="flex-1 rounded-lg bg-primary px-4 py-2 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-50"
        >
          {submitting ? 'Creating...' : 'Create Link'}
        </button>
      </div>
    </form>
  );
}
