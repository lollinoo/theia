/**
 * Renders the docked Hairline Spec-Sheet Inspector drawer for device, link, backup, and edit workflows.
 * Portals to document.body above canvas/view stacking contexts and preserves Escape dismissal semantics.
 */
import type React from 'react';
import { useEffect, useLayoutEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { MaterialIcon } from './MaterialIcon';

interface SidePanelProps {
  open: boolean;
  onClose: () => void;
  title: string;
  children: React.ReactNode;
  testId?: string;
}

/** Renders the SidePanel component within the UI component boundary. */
export function SidePanel({ open, onClose, title, children, testId }: SidePanelProps) {
  const onCloseRef = useRef(onClose);

  useLayoutEffect(() => {
    onCloseRef.current = onClose;
  }, [onClose]);

  useEffect(() => {
    if (!open) return;

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onCloseRef.current();
      }
    };

    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [open]);

  const panel = (
    <div
      data-testid={testId}
      aria-hidden={!open}
      inert={!open}
      className={`fixed right-0 top-0 z-40 flex h-full w-[min(440px,100vw)] transform flex-col border-l border-outline bg-surface transition-transform duration-200 ease-out ${
        open ? 'translate-x-0' : 'translate-x-full invisible pointer-events-none'
      }`}
    >
      <div className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-outline bg-surface-container px-4 py-3 transition-colors duration-200">
        <h2 className="min-w-0 truncate text-sm font-semibold tracking-tight text-on-bg">
          {title}
        </h2>
        <button
          type="button"
          onClick={onClose}
          aria-label="Close"
          className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-transparent text-on-bg-secondary transition-colors duration-150 hover:border-outline hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-surface-container"
          title="Close"
        >
          <MaterialIcon name="close" size={18} />
        </button>
      </div>
      <div className="flex-1 overflow-y-auto p-4 sm:p-5">{children}</div>
    </div>
  );

  return createPortal(panel, document.body);
}
