/**
 * Sanitizes server-provided download URLs before rendering them in anchor href attributes.
 * Permits relative `/api/...` paths (excluding protocol-relative `//`) and same-origin
 * `http:` / `https:` URLs, returning `fallback` for anything unsafe or malformed.
 */
export function sanitizeDownloadUrl(rawUrl: string | null | undefined, fallback = ''): string {
  if (typeof rawUrl !== 'string') {
    return fallback;
  }
  const trimmed = rawUrl.trim();
  if (!trimmed) {
    return fallback;
  }

  // Reject control characters and backslashes that browsers can normalize into host prefixes.
  for (let i = 0; i < trimmed.length; i += 1) {
    const code = trimmed.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f || code === 0x5c) {
      return fallback;
    }
  }

  if (trimmed.startsWith('/')) {
    if (trimmed.startsWith('//') || !trimmed.startsWith('/api/')) {
      return fallback;
    }
    return trimmed;
  }

  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') {
      return fallback;
    }
    if (
      typeof window !== 'undefined' &&
      window.location?.origin &&
      parsed.origin === window.location.origin
    ) {
      return parsed.toString();
    }
    return fallback;
  } catch {
    return fallback;
  }
}
