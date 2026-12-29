/**
 * Provides validation utility behavior shared by frontend workflows.
 * Keeps non-UI policy and formatting rules reusable across components.
 */
// --- Constants ---

/** Maximum length for general string fields (mirrors Phase 20 backend limit). */
export const MAX_STRING_LENGTH = 255;

/** Allowed SNMP v3 authentication protocols (mirrors Phase 20 backend allowlist). */
export const SNMP_AUTH_PROTOCOLS = [
  'MD5',
  'SHA',
  'SHA-224',
  'SHA-256',
  'SHA-384',
  'SHA-512',
] as const;

/** Allowed SNMP v3 privacy protocols (mirrors Phase 20 backend allowlist). */
export const SNMP_PRIV_PROTOCOLS = ['DES', 'AES'] as const;

/** Allowed SNMP v3 security levels (mirrors Phase 20 backend allowlist). */
export const SNMP_SECURITY_LEVELS = ['noAuthNoPriv', 'authNoPriv', 'authPriv'] as const;

/** Allowed backup interval values in hours (mirrors Phase 20 backend allowlist). */
export const INTERVAL_ALLOWLIST = [0, 6, 12, 24, 48, 168] as const;

// --- Validators ---

/**
 * Validates that a field is not empty after trimming.
 * Returns an error message string or null if valid.
 */
export function validateRequired(value: string, fieldName: string): string | null {
  if (value.trim() === '') {
    return `${fieldName} is required`;
  }
  return null;
}

/**
 * Validates that a string does not exceed the maximum length.
 * Empty strings are not a length violation (use validateRequired separately).
 * Returns an error message string or null if valid.
 */
export function validateMaxLength(value: string, max: number, fieldName: string): string | null {
  if (value.length > max) {
    return `${fieldName} must be ${max} characters or fewer`;
  }
  return null;
}

function isValidIPv6(value: string): boolean {
  if (!value.includes(':') || value.includes(':::')) {
    return false;
  }
  const doubleColonParts = value.split('::');
  if (doubleColonParts.length > 2) {
    return false;
  }
  const hexGroupRegex = /^[0-9a-fA-F]{1,4}$/;
  if (doubleColonParts.length === 2) {
    if (value.startsWith(':') && !value.startsWith('::')) return false;
    if (value.endsWith(':') && !value.endsWith('::')) return false;
    const [left, right] = doubleColonParts;
    const leftGroups = left ? left.split(':') : [];
    const rightGroups = right ? right.split(':') : [];
    const totalGroups = leftGroups.length + rightGroups.length;
    if (totalGroups > 7) {
      return false;
    }
    return leftGroups.concat(rightGroups).every((g) => hexGroupRegex.test(g));
  } else {
    const groups = value.split(':');
    if (groups.length !== 8) {
      return false;
    }
    return groups.every((g) => hexGroupRegex.test(g));
  }
}

/**
 * Validates that a value is a valid IP address (v4 or v6) or RFC 1123 hostname.
 * Returns an error message string or null if valid.
 */
export function validateIPOrHostname(value: string): string | null {
  const trimmed = value.trim();
  if (trimmed === '') {
    return 'IP address or hostname is required';
  }

  // Try IPv4: four octets each 0-255
  const ipv4Regex = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/;
  const ipv4Match = ipv4Regex.exec(trimmed);
  if (ipv4Match) {
    const octets = [ipv4Match[1], ipv4Match[2], ipv4Match[3], ipv4Match[4]];
    const valid = octets.every((o) => {
      const n = parseInt(o, 10);
      return n >= 0 && n <= 255;
    });
    if (valid) return null;
  }

  // Try IPv6: contains ':' and valid group structure
  if (trimmed.includes(':')) {
    if (isValidIPv6(trimmed)) {
      return null;
    }
    return 'Invalid IP address or hostname';
  }

  // Try hostname: total length <= 253, each label starts/ends with alphanumeric
  // and may contain hyphens in the middle (RFC 1123). Intermediate numeric labels
  // (e.g. "sw-core.10.corp.local") are allowed, while the final TLD label must
  // contain at least one letter (rejecting bare numbers like "12345" and malformed
  // IPv4 strings like "999.1.1.1").
  if (trimmed.length > 253) {
    return 'Invalid IP address or hostname';
  }

  const labelRegex = /^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/;
  const hasLetter = /[a-zA-Z]/;
  const labels = trimmed.split('.');
  const lastLabel = labels[labels.length - 1] ?? '';
  const hostnameValid =
    labels.every((label) => labelRegex.test(label)) && hasLetter.test(lastLabel);
  if (hostnameValid) {
    return null;
  }

  return 'Invalid IP address or hostname';
}

/**
 * Validates that a value is a valid TCP port (1-65535).
 * Returns an error message string or null if valid.
 */
export function validatePort(value: string | number, fieldName: string): string | null {
  const strValue = String(value);
  if (strValue.trim() === '') {
    return `${fieldName} is required`;
  }

  const n = parseInt(strValue, 10);
  if (isNaN(n) || String(n) !== strValue.trim()) {
    return `${fieldName} must be a number`;
  }

  if (n < 1 || n > 65535) {
    return `${fieldName} must be between 1 and 65535`;
  }

  return null;
}

/**
 * Strictly validates a local WinBox bridge TCP port (integer in 1..65535 with no extra
 * characters, whitespace, path, or authority delimiters) and falls back to `fallback`.
 */
export function sanitizeBridgePort(
  port: string | number | null | undefined,
  fallback = '1337',
): string {
  if (typeof port === 'number') {
    if (Number.isInteger(port) && port >= 1 && port <= 65535) {
      return String(port);
    }
    return fallback;
  }

  if (typeof port === 'string' && /^[1-9]\d{0,4}$/.test(port)) {
    const parsed = Number(port);
    if (parsed >= 1 && parsed <= 65535) {
      return port;
    }
  }

  return fallback;
}

/**
 * Validates that a value is a valid http/https URL.
 * Empty values are treated as valid (URLs are optional fields).
 * Returns an error message string or null if valid.
 */
export function validateURL(value: string, _fieldName: string): string | null {
  const trimmed = value.trim();
  if (trimmed === '') {
    return null;
  }

  const lower = trimmed.toLowerCase();
  if (!lower.startsWith('http://') && !lower.startsWith('https://')) {
    return 'URL must start with http:// or https://';
  }

  try {
    const url = new URL(trimmed);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') {
      return 'URL must start with http:// or https://';
    }
    if (!url.hostname) {
      return 'URL must have a host';
    }
  } catch (err) {
    // new URL('http://') throws TypeError; distinguish "no host" from "malformed"
    const msg = err instanceof Error ? err.message : '';
    if (msg.toLowerCase().includes('host') || lower === 'http://' || lower === 'https://') {
      return 'URL must have a host';
    }
    return 'URL must start with http:// or https://';
  }

  return null;
}

/**
 * Validates that a value is an allowed SNMP v3 authentication protocol.
 * Returns an error message string or null if valid.
 */
export function validateSNMPv3Auth(protocol: string): string | null {
  const allowed: readonly string[] = SNMP_AUTH_PROTOCOLS;
  if (!allowed.includes(protocol)) {
    return `Auth protocol must be one of: ${SNMP_AUTH_PROTOCOLS.join(', ')}`;
  }
  return null;
}

/**
 * Validates that a value is an allowed SNMP v3 privacy protocol.
 * Returns an error message string or null if valid.
 */
export function validateSNMPv3Priv(protocol: string): string | null {
  const allowed: readonly string[] = SNMP_PRIV_PROTOCOLS;
  if (!allowed.includes(protocol)) {
    return `Privacy protocol must be one of: ${SNMP_PRIV_PROTOCOLS.join(', ')}`;
  }
  return null;
}

/**
 * Validates that a value is an allowed SNMP v3 security level.
 * Returns an error message string or null if valid.
 */
export function validateSNMPv3SecurityLevel(level: string): string | null {
  const allowed: readonly string[] = SNMP_SECURITY_LEVELS;
  if (!allowed.includes(level)) {
    return `Security level must be one of: ${SNMP_SECURITY_LEVELS.join(', ')}`;
  }
  return null;
}

/**
 * Validates that a value is in the allowed backup interval allowlist.
 * Returns an error message string or null if valid.
 */
export function validateIntervalAllowlist(value: string): string | null {
  const trimmed = value.trim();
  const n = parseInt(trimmed, 10);
  const allowed: readonly number[] = INTERVAL_ALLOWLIST;
  if (!/^-?\d+$/.test(trimmed) || isNaN(n) || !allowed.includes(n)) {
    return `Interval must be one of: ${INTERVAL_ALLOWLIST.join(', ')}`;
  }
  return null;
}

/**
 * Validates that a retention count is a number between 1 and 365.
 * Returns an error message string or null if valid.
 */
export function validateRetentionCount(value: string): string | null {
  const trimmed = value.trim();
  const n = parseInt(trimmed, 10);
  if (!/^-?\d+$/.test(trimmed) || isNaN(n)) {
    return 'Retention count must be a number';
  }
  if (n < 1 || n > 365) {
    return 'Retention count must be between 1 and 365';
  }
  return null;
}
