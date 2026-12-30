/**
 * Provides an accessible modal dialog shell with Escape handling, focus trapping, and focus return.
 * Centralizes ARIA dialog semantics so modals across the app behave consistently for keyboard users.
 */
import { type ReactNode, useEffect, useLayoutEffect, useRef } from 'react';

/** Props contract for the accessible reusable ModalDialog shell. */
export interface ModalDialogProps {
  open: boolean;
  onClose: () => void;
  titleId: string;
  closeDisabled?: boolean;
  overlayClassName?: string;
  panelClassName?: string;
  children: ReactNode;
}

const DEFAULT_OVERLAY_CLASS =
  'fixed inset-0 z-50 flex items-center justify-center bg-[#07110d]/65 px-4';
const DEFAULT_PANEL_CLASS =
  'w-full max-w-md rounded-xl border border-outline-strong bg-surface p-5 shadow-panel outline-none';

const FOCUSABLE_SELECTOR = [
  'a[href]',
  'area[href]',
  'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
  '[contenteditable="true"]',
].join(', ');

function getFocusableElements(container: HTMLElement): HTMLElement[] {
  const candidates = Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR));
  return candidates.filter((element) => {
    if (
      element.hidden ||
      element.getAttribute('aria-hidden') === 'true' ||
      element.hasAttribute('inert') ||
      element.closest('[hidden], [aria-hidden="true"], [inert], fieldset[disabled]') !== null
    ) {
      return false;
    }
    const style = window.getComputedStyle(element);
    return style.display !== 'none' && style.visibility !== 'hidden';
  });
}

/** Renders an accessible modal dialog overlay with keyboard focus trapping and Escape dismissal. */
export function ModalDialog({
  open,
  onClose,
  titleId,
  closeDisabled = false,
  overlayClassName,
  panelClassName,
  children,
}: ModalDialogProps) {
  const panelRef = useRef<HTMLDivElement | null>(null);
  const onCloseRef = useRef(onClose);
  const closeDisabledRef = useRef(closeDisabled);

  useLayoutEffect(() => {
    onCloseRef.current = onClose;
    closeDisabledRef.current = closeDisabled;
  }, [closeDisabled, onClose]);

  useEffect(() => {
    if (!open) {
      return;
    }

    const panel = panelRef.current;
    const previouslyFocused =
      document.activeElement instanceof HTMLElement ? document.activeElement : null;

    if (panel && !panel.contains(document.activeElement)) {
      const focusables = getFocusableElements(panel);
      const preferredTarget =
        focusables.find(
          (element) => element.hasAttribute('data-autofocus') || element.hasAttribute('autofocus'),
        ) ??
        focusables[0] ??
        panel;
      preferredTarget.focus();
    }

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        if (!closeDisabledRef.current) {
          onCloseRef.current();
        }
        return;
      }

      if (event.key !== 'Tab' || !panel) {
        return;
      }

      const focusables = getFocusableElements(panel);
      if (focusables.length === 0) {
        event.preventDefault();
        panel.focus();
        return;
      }

      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      const activeElement = document.activeElement;

      if (event.shiftKey) {
        if (activeElement === first || activeElement === panel || !panel.contains(activeElement)) {
          event.preventDefault();
          last.focus();
        }
      } else if (activeElement === last || !panel.contains(activeElement)) {
        event.preventDefault();
        first.focus();
      }
    };

    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('keydown', handleKeyDown);
      if (previouslyFocused?.isConnected) {
        previouslyFocused.focus();
      }
    };
  }, [open]);

  if (!open) {
    return null;
  }

  return (
    <div className={overlayClassName ?? DEFAULT_OVERLAY_CLASS}>
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        className={panelClassName ?? DEFAULT_PANEL_CLASS}
      >
        {children}
      </div>
    </div>
  );
}

export default ModalDialog;
