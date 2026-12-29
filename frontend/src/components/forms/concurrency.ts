/**
 * Provides bounded concurrency execution helpers for bulk form mutations.
 * Keeps request fan-out limits explicit and reusable across panels.
 */

/** Default maximum number of in-flight requests executed concurrently in bulk actions. */
export const DEFAULT_BULK_CONCURRENCY = 6;

/**
 * Runs an async worker over items with bounded concurrency, preserving output order
 * and returning settled results like Promise.allSettled.
 */
export async function mapWithConcurrency<T, R>(
  items: readonly T[],
  limit: number,
  worker: (item: T, index: number) => Promise<R>,
): Promise<PromiseSettledResult<R>[]> {
  if (items.length === 0) {
    return [];
  }

  const effectiveLimit = Math.min(items.length, Math.max(1, Math.floor(limit)));
  const results = new Array<PromiseSettledResult<R>>(items.length);
  let nextIndex = 0;

  async function runWorker(): Promise<void> {
    while (nextIndex < items.length) {
      const currentIndex = nextIndex;
      nextIndex += 1;
      try {
        const value = await worker(items[currentIndex], currentIndex);
        results[currentIndex] = { status: 'fulfilled', value };
      } catch (reason) {
        results[currentIndex] = { status: 'rejected', reason };
      }
    }
  }

  await Promise.all(Array.from({ length: effectiveLimit }, () => runWorker()));
  return results;
}
