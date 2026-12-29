import { describe, expect, it } from 'vitest';
import { sanitizeDownloadUrl } from './downloadUrl';

describe('sanitizeDownloadUrl', () => {
  it('allows relative /api/ download paths and rejects protocol-relative or non-api paths', () => {
    expect(sanitizeDownloadUrl('/api/v1/backup-files/f1/download')).toBe(
      '/api/v1/backup-files/f1/download',
    );
    expect(sanitizeDownloadUrl('//evil.example/steal', '/api/v1/fallback')).toBe(
      '/api/v1/fallback',
    );
    expect(sanitizeDownloadUrl('/other/path', '/api/v1/fallback')).toBe('/api/v1/fallback');
  });

  it('rejects javascript:, data:, and control-character URLs', () => {
    expect(sanitizeDownloadUrl('javascript:alert(1)', '/api/v1/fallback')).toBe('/api/v1/fallback');
    expect(sanitizeDownloadUrl('data:text/html,<script>', '')).toBe('');
    expect(sanitizeDownloadUrl('/api/v1/test\nheader', '')).toBe('');
    expect(sanitizeDownloadUrl('/api/v1\\evil', '')).toBe('');
  });

  it('allows same-origin URLs and rejects off-origin external URLs', () => {
    expect(sanitizeDownloadUrl('https://github.com/org/repo/releases/download/v1/bin', '')).toBe(
      '',
    );
    expect(sanitizeDownloadUrl('http://insecure.example/bin', '')).toBe('');
    expect(sanitizeDownloadUrl(`${window.location.origin}/api/v1/download/bin`, '')).toBe(
      `${window.location.origin}/api/v1/download/bin`,
    );
  });
});
