/**
 * Renders the quick device search overlay (Ctrl+K) in Pine Spec Sheet style.
 * Uses an opaque hairline-bordered floating surface with tabular monospace IP metadata.
 */
import { useEffect, useMemo, useRef, useState } from 'react';
import type { Device } from '../types/api';
import { VendorIcon } from './icons/VendorIcon';
import { MaterialIcon } from './MaterialIcon';

interface SearchOverlayProps {
  devices: Device[];
  onSelectDevice: (deviceId: string) => void;
}

export default function SearchOverlay({ devices, onSelectDevice }: SearchOverlayProps) {
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  const trimmedQuery = query.trim();

  useEffect(() => {
    if (trimmedQuery.length === 0) {
      setDebouncedQuery('');
      return;
    }

    const timeout = window.setTimeout(() => {
      setDebouncedQuery(trimmedQuery);
    }, 150);

    return () => {
      window.clearTimeout(timeout);
    };
  }, [trimmedQuery]);

  const isSearching = trimmedQuery.length > 0 && trimmedQuery !== debouncedQuery;

  const results = useMemo(() => {
    const normalizedQuery = debouncedQuery.toLowerCase();
    if (normalizedQuery.length === 0) {
      return [];
    }
    return devices
      .filter((device) => {
        const hostname = device.hostname.toLowerCase();
        const ip = device.ip.toLowerCase();
        const sysName = (device.sys_name || '').toLowerCase();
        const displayName = (device.tags?.display_name || '').toLowerCase();
        return (
          hostname.includes(normalizedQuery) ||
          ip.includes(normalizedQuery) ||
          sysName.includes(normalizedQuery) ||
          displayName.includes(normalizedQuery)
        );
      })
      .slice(0, 8);
  }, [devices, debouncedQuery]);

  const showDropdown = trimmedQuery.length > 0;

  function handleSelect(deviceId: string) {
    onSelectDevice(deviceId);
    setQuery('');
    setDebouncedQuery('');
  }

  return (
    <div
      data-testid="search-overlay"
      className="pointer-events-none fixed left-4 top-20 z-30 w-[min(420px,calc(100vw-2rem))] lg:left-[4.5rem]"
    >
      <div className="pointer-events-auto overflow-hidden rounded-xl border border-outline-strong bg-elevated shadow-panel">
        <label className="flex items-center gap-2.5 border-b border-outline bg-surface-container px-3.5 py-2.5">
          <MaterialIcon name="search" size={18} className="shrink-0 text-on-bg-secondary" />
          <input
            ref={inputRef}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Escape') {
                setQuery('');
                setDebouncedQuery('');
                return;
              }

              if (event.key === 'Enter' && !isSearching && results[0]) {
                handleSelect(results[0].id);
              }
            }}
            placeholder="Search devices..."
            className="w-full border-0 bg-transparent text-sm text-on-bg outline-none placeholder:text-on-bg-muted"
          />
        </label>
        {showDropdown ? (
          <div className="divide-y divide-outline/70 bg-surface">
            {isSearching ? (
              <p role="status" className="px-3.5 py-3 text-xs text-on-bg-secondary">
                Searching...
              </p>
            ) : results.length > 0 ? (
              results.map((device) => (
                <button
                  key={device.id}
                  type="button"
                  onClick={() => handleSelect(device.id)}
                  className="flex w-full items-center gap-3 px-3.5 py-2.5 text-left transition-colors duration-150 hover:bg-surface-container-high focus-visible:bg-surface-container-high focus-visible:outline-none"
                >
                  <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-outline bg-surface-container">
                    <VendorIcon vendor={device.vendor || ''} size={18} />
                  </div>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium text-on-bg">
                      {device.tags?.display_name || device.sys_name || device.hostname || device.ip}
                    </p>
                    <p className="truncate font-mono text-xs theia-tabular text-on-bg-secondary">
                      {device.ip || 'No IP'}
                    </p>
                  </div>
                </button>
              ))
            ) : (
              <p className="px-3.5 py-3 text-xs text-on-bg-secondary">No devices found</p>
            )}
          </div>
        ) : null}
      </div>
    </div>
  );
}
