/**
 * Exercises use canvas menus topology canvas behavior so refactors preserve the documented contract.
 */
import { renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import { useCanvasMenus } from './useCanvasMenus';

describe('useCanvasMenus', () => {
  it('does not expose global settings as a canvas shortcut', () => {
    const reactFlow = {
      zoomIn: vi.fn(),
      zoomOut: vi.fn(),
      fitView: vi.fn(),
    };

    const { result } = renderHook(() => useCanvasMenus({ reactFlow: reactFlow as never }));

    expect(result.current.shortcuts).not.toHaveProperty('settings');
  });

  it('uses fitViewPaddingRef or onZoomFit when triggering the zoomFit shortcut', () => {
    const reactFlow = {
      zoomIn: vi.fn(),
      zoomOut: vi.fn(),
      fitView: vi.fn(),
    };
    const fitViewPaddingRef = { current: 0.04 as const };

    const { result } = renderHook(() =>
      useCanvasMenus({ reactFlow: reactFlow as never, fitViewPaddingRef }),
    );
    result.current.shortcuts.zoomFit.handler();
    expect(reactFlow.fitView).toHaveBeenCalledWith({ padding: 0.04, duration: 280 });

    const onZoomFit = vi.fn();
    const { result: customResult } = renderHook(() =>
      useCanvasMenus({ reactFlow: reactFlow as never, onZoomFit }),
    );
    customResult.current.shortcuts.zoomFit.handler();
    expect(onZoomFit).toHaveBeenCalledOnce();
  });
});
