/**
 * Renders shortcut help UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { MaterialIcon } from './MaterialIcon';

interface ShortcutHelpProps {
  open: boolean;
  onClose: () => void;
}

/** Renders the ShortcutHelp component within the UI component boundary. */
export function ShortcutHelp({ open, onClose }: ShortcutHelpProps) {
  const [isMac, setIsMac] = useState(false);
  const onCloseRef = useRef(onClose);

  useLayoutEffect(() => {
    onCloseRef.current = onClose;
  }, [onClose]);

  useEffect(() => {
    setIsMac(navigator.platform.toUpperCase().indexOf('MAC') >= 0);
  }, []);

  useEffect(() => {
    if (!open) return;

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onCloseRef.current();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [open]);

  if (!open) return null;

  const modifier = isMac ? '⌘' : 'Ctrl';

  const shortcuts = [
    { key: `${modifier}+K`, action: 'Search' },
    { key: 'A', action: 'Add device' },
    { key: '+ / - / 0', action: 'Zoom In/Out/Fit' },
    { key: 'Shift + Drag (Edit)', action: 'Select nodes (rubber band)' },
    { key: '?', action: 'Shortcuts help' },
    { key: 'Esc', action: 'Close panel/menu' },
  ];

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-[#07110d]/65 px-4">
      <button
        type="button"
        className="absolute inset-0 h-full w-full cursor-default"
        aria-label="Close keyboard shortcuts"
        onMouseDown={onClose}
      />
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="shortcut-help-title"
        className="relative z-10 w-full max-w-md overflow-hidden rounded-xl border border-outline-strong bg-surface shadow-panel"
      >
        <div className="flex items-center justify-between border-b border-outline bg-surface-container px-5 py-3.5">
          <h2 id="shortcut-help-title" className="text-sm font-semibold tracking-tight text-on-bg">
            Keyboard Shortcuts
          </h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="inline-flex h-8 w-8 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
          >
            <MaterialIcon name="close" size={18} />
          </button>
        </div>

        <div className="divide-y divide-outline/70 px-5 py-2">
          {shortcuts.map((s) => (
            <div key={s.key} className="flex items-center justify-between gap-4 py-2.5 text-xs">
              <span className="text-on-bg-secondary">{s.action}</span>
              <kbd className="rounded border border-outline bg-surface-container px-2 py-0.5 font-mono text-[11px] font-medium theia-tabular text-on-bg">
                {s.key}
              </kbd>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
