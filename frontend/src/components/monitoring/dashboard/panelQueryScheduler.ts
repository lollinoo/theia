/**
 * Bounded concurrency queue for dashboard panel queries with AbortSignal cancellation.
 * Prevents 65-panel dashboards from bursting backend and VictoriaMetrics connections.
 */

export const MAX_CONCURRENT_PANEL_QUERIES = 6;

interface QueuedTask {
  run: () => void;
  cancel: () => void;
}

function createAbortError(): Error {
  const err = new Error('Panel query aborted');
  err.name = 'AbortError';
  return err;
}

/** Coordinates bounded concurrent execution of asynchronous panel fetch tasks. */
export class PanelQueryScheduler {
  private readonly maxConcurrent: number;
  private active = 0;
  private readonly queue: QueuedTask[] = [];

  constructor(maxConcurrent = MAX_CONCURRENT_PANEL_QUERIES) {
    this.maxConcurrent = Math.max(1, Math.trunc(maxConcurrent));
  }

  /** Number of tasks currently executing in flight. */
  get activeCount(): number {
    return this.active;
  }

  /** Number of tasks waiting in the FIFO queue. */
  get pendingCount(): number {
    return this.queue.length;
  }

  /**
   * Enqueues an async task under the concurrency cap. If `signal` aborts while the task
   * is still queued, it is removed immediately and never starts executing.
   */
  schedule<T>(task: (signal: AbortSignal) => Promise<T>, signal?: AbortSignal): Promise<T> {
    if (signal?.aborted) {
      return Promise.reject(createAbortError());
    }

    return new Promise<T>((resolve, reject) => {
      const controller = new AbortController();
      let settled = false;

      const onExternalAbort = () => {
        controller.abort();
        const idx = this.queue.indexOf(entry);
        if (idx !== -1) {
          this.queue.splice(idx, 1);
          if (!settled) {
            settled = true;
            signal?.removeEventListener('abort', onExternalAbort);
            reject(createAbortError());
          }
        }
      };

      const entry: QueuedTask = {
        run: () => {
          if (signal?.aborted || controller.signal.aborted) {
            if (!settled) {
              settled = true;
              signal?.removeEventListener('abort', onExternalAbort);
              reject(createAbortError());
            }
            this.pump();
            return;
          }

          this.active += 1;
          Promise.resolve()
            .then(() => task(controller.signal))
            .then(
              (result) => {
                if (!settled) {
                  settled = true;
                  resolve(result);
                }
              },
              (err: unknown) => {
                if (!settled) {
                  settled = true;
                  reject(err);
                }
              },
            )
            .finally(() => {
              signal?.removeEventListener('abort', onExternalAbort);
              this.active = Math.max(0, this.active - 1);
              this.pump();
            });
        },
        cancel: onExternalAbort,
      };

      if (signal) {
        signal.addEventListener('abort', onExternalAbort, { once: true });
      }

      this.queue.push(entry);
      this.pump();
    });
  }

  private pump(): void {
    while (this.active < this.maxConcurrent && this.queue.length > 0) {
      const next = this.queue.shift();
      next?.run();
    }
  }
}

/** Shared default scheduler instance used across dashboard panels. */
export const defaultPanelQueryScheduler = new PanelQueryScheduler(MAX_CONCURRENT_PANEL_QUERIES);
