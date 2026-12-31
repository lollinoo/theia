/**
 * Exercises the Pine Spec Sheet theme contrast contract across Dark (mineral slate),
 * Light (birch paper), and the Committed Deep-Pine navigation rail.
 * Enforces WCAG AA (>= 4.5:1 body/status, >= 7:1 primary ink) and surface separation math.
 */
import { readFileSync } from 'fs';
import { join } from 'path';
import { describe, expect, it } from 'vitest';

const css = readFileSync(join(__dirname, '../../index.css'), 'utf-8').replace(/\r\n/g, '\n');

function extractThemeBlock(marker: string): string {
  const markerIndex = css.indexOf(marker);
  if (markerIndex < 0) {
    throw new Error(`Missing theme marker ${marker}`);
  }

  const openIndex = css.indexOf('{', markerIndex);
  const closeIndex = css.indexOf('\n}', openIndex);
  if (openIndex < 0 || closeIndex < 0) {
    throw new Error(`Missing block for ${marker}`);
  }

  return css.slice(openIndex + 1, closeIndex);
}

function token(block: string, name: string): string {
  const match = block.match(new RegExp(`${name}:\\s*(#[0-9a-fA-F]{6}|var\\(--[\\w-]+\\))`));
  if (!match) {
    throw new Error(`Missing token ${name}`);
  }

  const value = match[1];
  const alias = value.match(/^var\((--[\w-]+)\)$/);
  if (!alias) {
    return value;
  }

  return token(block, alias[1]);
}

function declaration(block: string, name: string): string {
  const match = block.match(new RegExp(`${name}:\\s*([^;]+);`));
  if (!match) {
    throw new Error(`Missing declaration ${name}`);
  }

  return match[1].trim();
}

function channelToLinear(value: number): number {
  const normalized = value / 255;
  if (normalized <= 0.03928) {
    return normalized / 12.92;
  }
  return ((normalized + 0.055) / 1.055) ** 2.4;
}

function luminance(hex: string): number {
  const red = Number.parseInt(hex.slice(1, 3), 16);
  const green = Number.parseInt(hex.slice(3, 5), 16);
  const blue = Number.parseInt(hex.slice(5, 7), 16);
  return (
    0.2126 * channelToLinear(red) + 0.7152 * channelToLinear(green) + 0.0722 * channelToLinear(blue)
  );
}

function contrastRatio(foreground: string, background: string): number {
  const fg = luminance(foreground);
  const bg = luminance(background);
  const lighter = Math.max(fg, bg);
  const darker = Math.min(fg, bg);
  return (lighter + 0.05) / (darker + 0.05);
}

const darkBlock = extractThemeBlock(':root,\n[data-theme="dark"]');
const lightBlock = extractThemeBlock('[data-theme="light"]');
const tailwindThemeBlock = extractThemeBlock('@theme inline');

describe('Pine Spec Sheet theme contrast contract', () => {
  it('resolves recursive same-block token aliases', () => {
    const block = `
      --source: #123456;
      --alias: var(--source);
      --recursive-alias: var(--alias);
    `;

    expect(token(block, '--recursive-alias')).toBe('#123456');
  });

  it('uses a birch-paper light surface scale with crisp layer separation', () => {
    const lightSurfaceTokens = {
      background: token(lightBlock, '--theia-bg'),
      surface: token(lightBlock, '--theia-surface'),
      surfaceContainer: token(lightBlock, '--theia-surface-container'),
      surfaceContainerHigh: token(lightBlock, '--theia-surface-container-high'),
      elevated: token(lightBlock, '--theia-elevated'),
    };

    expect(lightSurfaceTokens).toEqual({
      background: '#eff2ee',
      surface: '#ffffff',
      surfaceContainer: '#f4f6f3',
      surfaceContainerHigh: '#e8ede9',
      elevated: '#ffffff',
    });

    const backgroundLuminance = luminance(lightSurfaceTokens.background);
    const surfaceLuminance = luminance(lightSurfaceTokens.surface);

    expect(
      backgroundLuminance,
      'light canvas should remain below pure-white sheet surfaces',
    ).toBeLessThanOrEqual(0.91);
    expect(
      surfaceLuminance - backgroundLuminance,
      'sheet surfaces need clear separation over birch-paper ground',
    ).toBeGreaterThanOrEqual(0.09);
  });

  it('uses a mineral-slate dark surface scale with clear layer separation', () => {
    const darkSurfaceTokens = {
      background: token(darkBlock, '--theia-bg'),
      surface: token(darkBlock, '--theia-surface'),
      surfaceContainer: token(darkBlock, '--theia-surface-container'),
      surfaceContainerHigh: token(darkBlock, '--theia-surface-container-high'),
      elevated: token(darkBlock, '--theia-elevated'),
    };

    expect(darkSurfaceTokens).toEqual({
      background: '#0f1413',
      surface: '#151b19',
      surfaceContainer: '#1b2320',
      surfaceContainerHigh: '#222c28',
      elevated: '#26312d',
    });
  });

  it('keeps Committed Deep-Pine rail text and accents WCAG AA compliant in both themes', () => {
    for (const [theme, block] of [
      ['dark', darkBlock],
      ['light', lightBlock],
    ] as const) {
      const railBg = token(block, '--theia-rail-bg');
      const railInk = token(block, '--theia-rail-ink');
      const railMuted = token(block, '--theia-rail-ink-muted');
      const railAccent = token(block, '--theia-rail-accent');

      expect(contrastRatio(railInk, railBg), `${theme} rail primary ink`).toBeGreaterThanOrEqual(7);
      expect(
        contrastRatio(railMuted, railBg),
        `${theme} rail pine-tinted secondary ink`,
      ).toBeGreaterThanOrEqual(4.5);
      expect(
        contrastRatio(railAccent, railBg),
        `${theme} rail accent indicator`,
      ).toBeGreaterThanOrEqual(4.5);
    }
  });

  it('keeps floating chrome matte opaque with zero decorative backdrop blur or bloom', () => {
    expect(declaration(lightBlock, '--nt-glass-backdrop')).toBe('none');
    expect(declaration(darkBlock, '--nt-glass-backdrop')).toBe('none');
    expect(declaration(lightBlock, '--nt-glow-bloom-opacity')).toBe('0');
    expect(declaration(darkBlock, '--nt-glow-bloom-opacity')).toBe('0');
    expect(token(lightBlock, '--theia-outline')).toBe('#ccd5cf');
    expect(token(darkBlock, '--theia-outline')).toBe('#2a3632');
  });

  it('keeps light-mode operational text and statuses WCAG AA readable on all primary surfaces', () => {
    const backgrounds = [
      token(lightBlock, '--theia-bg'),
      token(lightBlock, '--theia-surface'),
      token(lightBlock, '--theia-surface-container'),
      token(lightBlock, '--theia-surface-container-high'),
    ];
    const foregrounds = [
      ['primary', token(lightBlock, '--theia-text-primary'), 7],
      ['secondary', token(lightBlock, '--theia-text-secondary'), 4.5],
      ['muted', token(lightBlock, '--theia-text-muted'), 4.5],
      ['primary brand', token(lightBlock, '--theia-primary'), 4.5],
      ['status up', token(lightBlock, '--theia-status-ok'), 4.5],
      ['warning', token(lightBlock, '--theia-status-warning'), 4.5],
      ['probing', token(lightBlock, '--theia-status-probing'), 4.5],
      ['critical', token(lightBlock, '--theia-status-critical'), 4.5],
      ['down', token(lightBlock, '--theia-status-down'), 4.5],
    ] as const;

    for (const background of backgrounds) {
      for (const [label, foreground, minimum] of foregrounds) {
        expect(
          contrastRatio(foreground, background),
          `${label} ${foreground} on ${background}`,
        ).toBeGreaterThanOrEqual(minimum);
      }
    }

    expect(token(lightBlock, '--theia-text-primary')).not.toBe('#000000');
  });

  it('keeps dark-mode operational colors WCAG AA readable on primary surfaces', () => {
    const backgrounds = [
      token(darkBlock, '--theia-bg'),
      token(darkBlock, '--theia-surface'),
      token(darkBlock, '--theia-surface-container'),
      token(darkBlock, '--theia-surface-container-high'),
    ];
    const foregrounds = [
      ['primary text', token(darkBlock, '--theia-text-primary'), 7],
      ['secondary text', token(darkBlock, '--theia-text-secondary'), 4.5],
      ['muted text', token(darkBlock, '--theia-text-muted'), 4.5],
      ['primary verdigris', token(darkBlock, '--theia-primary'), 4.5],
      ['status up', token(darkBlock, '--theia-status-ok'), 4.5],
      ['warning', token(darkBlock, '--theia-status-warning'), 4.5],
      ['probing', token(darkBlock, '--theia-status-probing'), 4.5],
      ['critical', token(darkBlock, '--theia-status-critical'), 4.5],
      ['down', token(darkBlock, '--theia-status-down'), 4.5],
      ['unknown', token(darkBlock, '--theia-status-unknown'), 4.5],
    ] as const;

    for (const background of backgrounds) {
      for (const [label, foreground, minimum] of foregrounds) {
        expect(
          contrastRatio(foreground, background),
          `${label} ${foreground} on ${background}`,
        ).toBeGreaterThanOrEqual(minimum);
      }
    }
  });

  it('maintains distinct edge colors with >= 3:1 contrast against canvas backgrounds', () => {
    expect(
      contrastRatio(token(lightBlock, '--nt-edge-warning'), token(lightBlock, '--theia-bg')),
    ).toBeGreaterThanOrEqual(3);
    expect(
      contrastRatio(token(lightBlock, '--nt-edge-critical'), token(lightBlock, '--theia-bg')),
    ).toBeGreaterThanOrEqual(3);
    expect(
      contrastRatio(token(darkBlock, '--nt-edge-warning'), token(darkBlock, '--theia-bg')),
    ).toBeGreaterThanOrEqual(3);
    expect(
      contrastRatio(token(darkBlock, '--nt-edge-critical'), token(darkBlock, '--theia-bg')),
    ).toBeGreaterThanOrEqual(3);
  });

  it('defines a readable on-primary token for primary controls in both themes', () => {
    expect(declaration(tailwindThemeBlock, '--color-on-primary')).toBe('var(--theia-on-primary)');

    for (const [theme, block] of [
      ['dark', darkBlock],
      ['light', lightBlock],
    ] as const) {
      const foreground = token(block, '--theia-on-primary');
      const background = token(block, '--theia-primary');

      expect(
        contrastRatio(foreground, background),
        `${theme} on-primary ${foreground} on ${background}`,
      ).toBeGreaterThanOrEqual(4.5);
    }
  });

  it('keeps all 8 chart series palette tokens unique, mapped, and WCAG AA readable in both themes', () => {
    const chartIndices = [1, 2, 3, 4, 5, 6, 7, 8] as const;

    for (const index of chartIndices) {
      expect(declaration(tailwindThemeBlock, `--color-chart-${index}`)).toBe(
        `var(--theia-chart-${index})`,
      );
    }

    for (const [theme, block] of [
      ['dark', darkBlock],
      ['light', lightBlock],
    ] as const) {
      const backgrounds = [
        token(block, '--theia-bg'),
        token(block, '--theia-surface'),
        token(block, '--theia-surface-container'),
        token(block, '--theia-surface-container-high'),
      ];
      const seen = new Set<string>();

      for (const index of chartIndices) {
        const raw = declaration(block, `--theia-chart-${index}`);
        expect(raw, `${theme} --theia-chart-${index} must be 6-digit hex`).toMatch(
          /^#[0-9a-fA-F]{6}$/,
        );
        const normalized = raw.toLowerCase();
        expect(
          seen.has(normalized),
          `${theme} --theia-chart-${index} (${raw}) must be unique`,
        ).toBe(false);
        seen.add(normalized);

        for (const background of backgrounds) {
          expect(
            contrastRatio(raw, background),
            `${theme} --theia-chart-${index} (${raw}) on ${background}`,
          ).toBeGreaterThanOrEqual(4.5);
        }
      }
    }
  });

  it('does not use viewport-width font sizing for UI text', () => {
    expect(css).not.toMatch(/text-\[.*vw/);
    expect(css).not.toMatch(/font-size:\s*.*vw/);
  });
});
