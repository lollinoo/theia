/**
 * Pine Spec Sheet Architectural Surface Audit.
 * Enforces opaque hairline chrome discipline: zero decorative backdrop-blur classes
 * remain across component source files.
 */
import { readdirSync, readFileSync, statSync } from 'fs';
import { join } from 'path';
import { describe, expect, it } from 'vitest';

const COMPONENTS_DIR = join(__dirname, '..');

function getAllTsxFiles(dir: string): string[] {
  const files: string[] = [];
  const entries = readdirSync(dir);
  for (const entry of entries) {
    const fullPath = join(dir, entry);
    const stat = statSync(fullPath);
    if (stat.isDirectory() && entry !== '__tests__' && entry !== 'node_modules') {
      files.push(...getAllTsxFiles(fullPath));
    } else if (entry.endsWith('.tsx') && !entry.endsWith('.test.tsx')) {
      files.push(fullPath);
    }
  }
  return files;
}

describe('Pine Spec Sheet Architectural Surface Audit', () => {
  it('avoids decorative backdrop-blur utilities across all component files', () => {
    const files = getAllTsxFiles(COMPONENTS_DIR);
    const violations: string[] = [];

    for (const file of files) {
      const lines = readFileSync(file, 'utf-8').split('\n');
      lines.forEach((line, lineIndex) => {
        if (line.trimStart().startsWith('//') || line.trimStart().startsWith('*')) return;
        if (/backdrop-blur/.test(line)) {
          const relPath = file.replace(`${COMPONENTS_DIR}/`, '');
          violations.push(`${relPath}:${lineIndex + 1}: ${line.trim()}`);
        }
      });
    }

    if (violations.length > 0) {
      console.error(`Decorative backdrop-blur violations found:\n${violations.join('\n')}`);
    }
    expect(violations).toHaveLength(0);
  });
});
