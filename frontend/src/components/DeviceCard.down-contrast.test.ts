/**
 * Exercises device card down and probing contrast tokens under the Pine Spec Sheet palette.
 */
import { readFileSync } from 'node:fs';

const css = readFileSync('src/index.css', 'utf8');

function themeBlock(selector: string): string {
  const start = css.indexOf(selector);
  expect(start).toBeGreaterThanOrEqual(0);

  const nextThemeStart = css.indexOf('\n[data-theme="light"]', start + selector.length);
  const end =
    selector === '[data-theme="light"]' ? css.indexOf('\n@theme inline', start) : nextThemeStart;
  expect(end).toBeGreaterThan(start);

  return css.slice(start, end);
}

describe('DeviceCard down node contrast tokens', () => {
  it('uses high-contrast down vermilion tokens in dark mode', () => {
    const darkTheme = themeBlock(':root,\n[data-theme="dark"]');

    expect(darkTheme).toContain('--theia-status-down: #f85b66;');
    expect(darkTheme).toContain('--nt-node-down-border: #f85b66;');
    expect(darkTheme).toContain('--nt-node-down-badge-bg: rgba(248, 91, 102, 0.28);');
    expect(darkTheme).toContain('--nt-node-down-card-bg: #321519;');
    expect(darkTheme).toContain('--nt-node-down-panel-bg: rgba(248, 91, 102, 0.18);');
    expect(darkTheme).toContain('--nt-node-down-ring: rgba(248, 91, 102, 0.32);');
    expect(darkTheme).not.toContain('--nt-node-down-card-pulse-bg');
    expect(darkTheme).not.toContain('--nt-node-probing-card-pulse-bg');
  });

  it('uses high-contrast down vermilion tokens in light mode', () => {
    const lightTheme = themeBlock('[data-theme="light"]');

    expect(lightTheme).toContain('--theia-status-down: #b81d2b;');
    expect(lightTheme).toContain('--nt-node-down-border: #c81e2d;');
    expect(lightTheme).toContain('--nt-node-down-badge-bg: rgba(200, 30, 45, 0.16);');
    expect(lightTheme).toContain('--nt-node-down-card-bg: #fcebec;');
    expect(lightTheme).toContain('--nt-node-down-panel-bg: rgba(200, 30, 45, 0.1);');
    expect(lightTheme).toContain('--nt-node-down-ring: rgba(200, 30, 45, 0.22);');
    expect(lightTheme).not.toContain('--nt-node-down-card-pulse-bg');
    expect(lightTheme).not.toContain('--nt-node-probing-card-pulse-bg');
  });

  it('coordinates probing accents with high-contrast yellow tokens', () => {
    const darkTheme = themeBlock(':root,\n[data-theme="dark"]');
    const lightTheme = themeBlock('[data-theme="light"]');

    expect(darkTheme).toContain('--theia-status-probing: #f0d848;');
    expect(darkTheme).toContain('--nt-node-probing-border: #f0d848;');
    expect(darkTheme).toContain('--nt-node-probing-badge-bg: rgba(240, 216, 72, 0.22);');
    expect(darkTheme).toContain('--nt-node-probing-card-bg: rgba(240, 216, 72, 0.12);');
    expect(darkTheme).toContain('--nt-node-probing-ring: rgba(240, 216, 72, 0.28);');
    expect(lightTheme).toContain('--theia-status-probing: #735f00;');
    expect(lightTheme).toContain('--nt-node-probing-border: #9e7e00;');
    expect(lightTheme).toContain('--nt-node-probing-badge-bg: rgba(158, 126, 0, 0.16);');
    expect(lightTheme).toContain('--nt-node-probing-card-bg: #fbf7dc;');
    expect(lightTheme).toContain('--nt-node-probing-ring: rgba(158, 126, 0, 0.24);');
  });

  it('keeps whole-node status surfaces static', () => {
    expect(css).not.toContain('@keyframes topology-node-down-pulse');
    expect(css).not.toContain('@keyframes topology-node-status-pulse');
    expect(css).not.toContain('@keyframes topology-virtual-node-status-pulse');
    expect(css).not.toContain('.topology-node-down-pulse');
    expect(css).not.toContain('.topology-node-status-pulse');
    expect(css).not.toContain('.topology-virtual-node-status-pulse');
    expect(css).not.toContain('will-change: background-color');
    expect(css).not.toContain('0 0 34px var(--nt-node-down-glow)');
  });
});
