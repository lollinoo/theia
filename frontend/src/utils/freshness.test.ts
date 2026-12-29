/**
 * Exercises freshness and timestamp formatting utility behavior so refactors preserve the documented contract.
 */
import { describe, expect, it } from 'vitest';

import { formatPollingEvery, formatTimestamp } from './freshness';

describe('freshness helpers', () => {
  it('formats polling cadence copy for seconds and whole minutes', () => {
    expect(formatPollingEvery(30)).toBe('Polling every 30s');
    expect(formatPollingEvery(60)).toBe('Polling every 1m');
    expect(formatPollingEvery(90)).toBe('Polling every 90s');
    expect(formatPollingEvery(300)).toBe('Polling every 5m');
  });

  it('returns placeholder copy for non-positive, nullish, and non-finite intervals', () => {
    expect(formatPollingEvery(0)).toBe('Polling every --');
    expect(formatPollingEvery(-10)).toBe('Polling every --');
    expect(formatPollingEvery(null)).toBe('Polling every --');
    expect(formatPollingEvery(undefined)).toBe('Polling every --');
    expect(formatPollingEvery(Number.NaN)).toBe('Polling every --');
    expect(formatPollingEvery(Number.POSITIVE_INFINITY)).toBe('Polling every --');
    expect(formatPollingEvery(Number.NEGATIVE_INFINITY)).toBe('Polling every --');
  });

  it('formats valid timestamps and handles blank or invalid date strings safely', () => {
    const iso = '2026-04-30T12:00:00Z';
    expect(formatTimestamp(iso)).toBe(new Date(iso).toLocaleString());

    expect(formatTimestamp('')).toBe('N/A');
    expect(formatTimestamp('   ')).toBe('N/A');
    expect(formatTimestamp(null)).toBe('N/A');
    expect(formatTimestamp(undefined)).toBe('N/A');
    expect(formatTimestamp(null, 'Never')).toBe('Never');
    expect(formatTimestamp('', '—')).toBe('—');

    expect(formatTimestamp('not-a-real-date')).toBe('not-a-real-date');
    expect(formatTimestamp('not-a-real-date')).not.toBe('Invalid Date');
  });
});
