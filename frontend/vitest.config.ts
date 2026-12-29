/**
 * Defines Vitest frontend test-runner behavior.
 * Keeps this module's responsibility visible before implementation details.
 */
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    globals: true,
    include: ['./src/**/*.test.{ts,tsx}', './scripts/**/*.test.{ts,tsx}'],
    setupFiles: ['./src/test-setup.ts'],
    coverage: {
      provider: 'v8',
      reporter: ['text', 'lcov'],
      reportsDirectory: './coverage',
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/**/*.test.{ts,tsx}', 'src/test-setup.ts'],
      thresholds: {
        lines: 60,
        functions: 50,
        branches: 55,
        statements: 60,
      },
    },
  },
});
