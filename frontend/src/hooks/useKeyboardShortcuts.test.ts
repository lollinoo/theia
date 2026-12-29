/**
 * Exercises keyboard shortcut handling, editable target guards, modifier isolation, and listener stability.
 */
import { renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { type ShortcutHandler, useKeyboardShortcuts } from './useKeyboardShortcuts';

function setNavigatorPlatform(platform: string) {
  Object.defineProperty(window.navigator, 'platform', {
    configurable: true,
    value: platform,
  });
}

describe('useKeyboardShortcuts', () => {
  const originalPlatformDescriptor = Object.getOwnPropertyDescriptor(window.navigator, 'platform');

  afterEach(() => {
    vi.restoreAllMocks();
    if (originalPlatformDescriptor) {
      Object.defineProperty(window.navigator, 'platform', originalPlatformDescriptor);
    }
  });

  it('triggers matching single-key and primary-modifier shortcuts and prevents default', () => {
    setNavigatorPlatform('Linux x86_64');
    const onAdd = vi.fn();
    const onSearch = vi.fn();

    renderHook(() =>
      useKeyboardShortcuts({
        add: { key: 'a', description: 'Add device', handler: onAdd },
        search: { key: 'k', ctrl: true, description: 'Search', handler: onSearch },
      }),
    );

    const addEvent = new KeyboardEvent('keydown', { key: 'a', cancelable: true });
    window.dispatchEvent(addEvent);
    expect(onAdd).toHaveBeenCalledTimes(1);
    expect(addEvent.defaultPrevented).toBe(true);

    const searchEvent = new KeyboardEvent('keydown', {
      key: 'k',
      ctrlKey: true,
      cancelable: true,
    });
    window.dispatchEvent(searchEvent);
    expect(onSearch).toHaveBeenCalledTimes(1);
    expect(searchEvent.defaultPrevented).toBe(true);
  });

  it('ignores defaultPrevented, IME composing events, and non-Element targets without throwing', () => {
    setNavigatorPlatform('Linux x86_64');
    const onAdd = vi.fn();

    renderHook(() =>
      useKeyboardShortcuts({
        add: { key: 'a', description: 'Add device', handler: onAdd },
      }),
    );

    const preventedEvent = new KeyboardEvent('keydown', { key: 'a', cancelable: true });
    preventedEvent.preventDefault();
    window.dispatchEvent(preventedEvent);

    const composingEvent = new KeyboardEvent('keydown', {
      key: 'a',
      isComposing: true,
      cancelable: true,
    });
    window.dispatchEvent(composingEvent);

    expect(onAdd).not.toHaveBeenCalled();

    // Events dispatched directly on window have target === window (not an Element) and still work safely.
    const windowTargetEvent = new KeyboardEvent('keydown', { key: 'a', cancelable: true });
    Object.defineProperty(windowTargetEvent, 'target', { value: null });
    window.dispatchEvent(windowTargetEvent);
    expect(onAdd).toHaveBeenCalledTimes(1);
  });

  it('ignores shortcuts inside native inputs, contenteditable descendants, and ARIA textbox/combobox widgets', () => {
    setNavigatorPlatform('Linux x86_64');
    const onAdd = vi.fn();

    renderHook(() =>
      useKeyboardShortcuts({
        add: { key: 'a', description: 'Add device', handler: onAdd },
      }),
    );

    const input = document.createElement('input');
    const textarea = document.createElement('textarea');
    const select = document.createElement('select');
    const editableHost = document.createElement('div');
    editableHost.setAttribute('contenteditable', 'true');
    const editableChild = document.createElement('span');
    editableHost.appendChild(editableChild);
    const textbox = document.createElement('div');
    textbox.setAttribute('role', 'textbox');
    const combobox = document.createElement('div');
    combobox.setAttribute('role', 'combobox');
    const comboboxChild = document.createElement('span');
    combobox.appendChild(comboboxChild);

    document.body.append(input, textarea, select, editableHost, textbox, combobox);

    for (const target of [input, textarea, select, editableChild, textbox, comboboxChild]) {
      const event = new KeyboardEvent('keydown', { key: 'a', bubbles: true, cancelable: true });
      target.dispatchEvent(event);
    }

    expect(onAdd).not.toHaveBeenCalled();

    input.remove();
    textarea.remove();
    select.remove();
    editableHost.remove();
    textbox.remove();
    combobox.remove();
  });

  it('ignores Alt chords and non-primary modifier combinations on Linux/Windows and macOS', () => {
    setNavigatorPlatform('Linux x86_64');
    const onAdd = vi.fn();
    const onSearch = vi.fn();

    const { unmount } = renderHook(() =>
      useKeyboardShortcuts({
        add: { key: 'a', description: 'Add device', handler: onAdd },
        search: { key: 'k', ctrl: true, description: 'Search', handler: onSearch },
      }),
    );

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', altKey: true }));
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', metaKey: true }));
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true }));
    expect(onAdd).not.toHaveBeenCalled();
    expect(onSearch).not.toHaveBeenCalled();
    unmount();

    // On macOS, Meta is primary and Ctrl must not trigger single-key or Cmd shortcuts.
    setNavigatorPlatform('MacIntel');
    renderHook(() =>
      useKeyboardShortcuts({
        add: { key: 'a', description: 'Add device', handler: onAdd },
        search: { key: 'k', ctrl: true, description: 'Search', handler: onSearch },
      }),
    );

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', ctrlKey: true }));
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', altKey: true }));
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true }));
    expect(onAdd).not.toHaveBeenCalled();
    expect(onSearch).not.toHaveBeenCalled();

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true }));
    expect(onSearch).toHaveBeenCalledTimes(1);
  });

  it('binds window keydown listener once while always invoking the latest shortcut handlers', () => {
    setNavigatorPlatform('Linux x86_64');
    const addSpy = vi.spyOn(window, 'addEventListener');
    const firstHandler = vi.fn();
    const secondHandler = vi.fn();

    const { rerender } = renderHook(
      ({ shortcuts }: { shortcuts: Record<string, ShortcutHandler> }) =>
        useKeyboardShortcuts(shortcuts),
      {
        initialProps: {
          shortcuts: {
            add: { key: 'a', description: 'Add', handler: firstHandler },
          },
        },
      },
    );

    const keydownListenerCountAfterMount = addSpy.mock.calls.filter(
      ([eventName]) => eventName === 'keydown',
    ).length;

    rerender({
      shortcuts: {
        add: { key: 'a', description: 'Add', handler: secondHandler },
      },
    });

    const keydownListenerCountAfterRerender = addSpy.mock.calls.filter(
      ([eventName]) => eventName === 'keydown',
    ).length;

    expect(keydownListenerCountAfterMount).toBe(1);
    expect(keydownListenerCountAfterRerender).toBe(1);

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', cancelable: true }));
    expect(firstHandler).not.toHaveBeenCalled();
    expect(secondHandler).toHaveBeenCalledTimes(1);
  });
});
