/**
 * Exercises the runtime bootstrap cursor carrier independently from the WebSocket lifecycle.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  clearCanvasRuntimeBootstrap,
  getCanvasRuntimeBootstrap,
  publishCanvasRuntimeBootstrap,
  resetCanvasRuntimeBootstrap,
  subscribeCanvasRuntimeBootstrap,
} from './canvasRuntimeBootstrap';

const bootstrap = {
  snapshot: { devices: {}, links: {} },
  runtimeStreamId: 'runtime-stream-7',
  runtimeVersion: 7,
  runtimeIdentity: 'rt-sha256:7',
};

describe('canvasRuntimeBootstrap', () => {
  beforeEach(() => {
    resetCanvasRuntimeBootstrap();
  });

  it('stores and publishes the full runtime cursor', () => {
    const listener = vi.fn();
    const unsubscribe = subscribeCanvasRuntimeBootstrap(listener);

    publishCanvasRuntimeBootstrap(bootstrap);

    expect(getCanvasRuntimeBootstrap()).toEqual(bootstrap);
    expect(listener).toHaveBeenCalledWith(bootstrap);
    unsubscribe();
  });

  it('replays the current bootstrap to a late subscriber and clears it on reset', () => {
    publishCanvasRuntimeBootstrap(bootstrap);
    const listener = vi.fn();

    subscribeCanvasRuntimeBootstrap(listener);
    expect(listener).toHaveBeenCalledWith(bootstrap);

    resetCanvasRuntimeBootstrap();
    expect(getCanvasRuntimeBootstrap()).toBeNull();

    publishCanvasRuntimeBootstrap({ ...bootstrap, runtimeVersion: 8 });
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('clears the cached bootstrap via clearCanvasRuntimeBootstrap without detaching active subscribers', () => {
    const listener = vi.fn();
    subscribeCanvasRuntimeBootstrap(listener);

    publishCanvasRuntimeBootstrap(bootstrap);
    expect(getCanvasRuntimeBootstrap()).toEqual(bootstrap);
    expect(listener).toHaveBeenCalledTimes(1);

    clearCanvasRuntimeBootstrap();
    expect(getCanvasRuntimeBootstrap()).toBeNull();

    // Active subscribers stay attached and receive subsequent publishes.
    const nextBootstrap = { ...bootstrap, runtimeVersion: 9 };
    publishCanvasRuntimeBootstrap(nextBootstrap);
    expect(getCanvasRuntimeBootstrap()).toEqual(nextBootstrap);
    expect(listener).toHaveBeenCalledTimes(2);
    expect(listener).toHaveBeenLastCalledWith(nextBootstrap);
  });

  it('isolates listener exceptions so one throwing subscriber cannot block others', () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const throwingListener = vi.fn(() => {
      throw new Error('subscriber failure');
    });
    const healthyListener = vi.fn();

    subscribeCanvasRuntimeBootstrap(throwingListener);
    subscribeCanvasRuntimeBootstrap(healthyListener);

    expect(() => publishCanvasRuntimeBootstrap(bootstrap)).not.toThrow();
    expect(throwingListener).toHaveBeenCalledWith(bootstrap);
    expect(healthyListener).toHaveBeenCalledWith(bootstrap);
    expect(consoleError).toHaveBeenCalled();

    consoleError.mockRestore();
  });
});
