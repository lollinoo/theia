/**
 * Provides freshness and timestamp formatting utility behavior shared by frontend workflows.
 * Keeps non-UI policy and formatting rules reusable across components.
 */

/** Formats polling cadence copy for the shared frontend utility layer. */
export function formatPollingEvery(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds) || seconds <= 0) {
    return 'Polling every --';
  }

  if (seconds < 60) {
    return `Polling every ${seconds}s`;
  }

  if (seconds % 60 === 0) {
    return `Polling every ${seconds / 60}m`;
  }

  return `Polling every ${seconds}s`;
}

/**
 * Formats an ISO/date timestamp string using the user's locale without ever returning
 * "Invalid Date". Returns `emptyFallback` for blank/nullish input and the original string
 * if parsing fails.
 */
export function formatTimestamp(dateStr?: string | null, emptyFallback = 'N/A'): string {
  if (!dateStr || dateStr.trim() === '') {
    return emptyFallback;
  }

  const date = new Date(dateStr);
  if (Number.isNaN(date.getTime())) {
    return dateStr;
  }

  return date.toLocaleString();
}
