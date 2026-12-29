/**
 * Exercises bounded concurrency helper behavior for bulk form mutations.
 */
import { describe, expect, it } from 'vitest';
import { DEFAULT_BULK_CONCURRENCY, mapWithConcurrency } from './concurrency';

describe('mapWithConcurrency', () => {
  it('returns an empty array for empty input', async () => {
    const results = await mapWithConcurrency([], DEFAULT_BULK_CONCURRENCY, async () => 'x');
    expect(results).toEqual([]);
  });

  it('caps in-flight workers at the requested limit while preserving result order', async () => {
    const items = Array.from({ length: 14 }, (_, i) => i);
    let active = 0;
    let maxActive = 0;

    const results = await mapWithConcurrency(items, 4, async (item) => {
      active += 1;
      maxActive = Math.max(maxActive, active);
      await new Promise((resolve) => setTimeout(resolve, (items.length - item) % 5));
      active -= 1;
      return item * 10;
    });

    expect(maxActive).toBeLessThanOrEqual(4);
    expect(maxActive).toBe(4);
    expect(results).toEqual(items.map((item) => ({ status: 'fulfilled', value: item * 10 })));
  });

  it('captures mixed fulfilled and rejected results without short-circuiting', async () => {
    const results = await mapWithConcurrency(['ok-1', 'fail', 'ok-2'], 2, async (item) => {
      if (item === 'fail') {
        throw new Error('boom');
      }
      return item.toUpperCase();
    });

    expect(results[0]).toEqual({ status: 'fulfilled', value: 'OK-1' });
    expect(results[1].status).toBe('rejected');
    expect((results[1] as PromiseRejectedResult).reason).toBeInstanceOf(Error);
    expect(results[2]).toEqual({ status: 'fulfilled', value: 'OK-2' });
  });
});
