/**
 * Renders context menu UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { MaterialIcon } from './MaterialIcon';

/** Describes the context menu item contract used by the UI component boundary. */
export interface ContextMenuItem {
  label: string;
  onClick: () => void;
  variant?: 'danger' | 'default';
  disabled?: boolean;
  icon?: string;
  separator?: boolean;
  title?: string;
}

interface ContextMenuProps {
  items: ContextMenuItem[];
  position: { x: number; y: number };
  onClose: () => void;
}

/** Renders the ContextMenu component within the UI component boundary. */
export function ContextMenu({ items, position, onClose }: ContextMenuProps) {
  const menuRef = useRef<HTMLDivElement>(null);
  const onCloseRef = useRef(onClose);
  const [adjustedPosition, setAdjustedPosition] = useState<{ x: number; y: number } | null>(null);
  const { x: posX, y: posY } = position;

  useLayoutEffect(() => {
    onCloseRef.current = onClose;
  }, [onClose]);

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onCloseRef.current();
    };
    const handleClickOutside = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        onCloseRef.current();
      }
    };

    window.addEventListener('keydown', handleKeyDown);
    window.addEventListener('mousedown', handleClickOutside);

    return () => {
      window.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('mousedown', handleClickOutside);
    };
  }, []);

  useLayoutEffect(() => {
    if (!menuRef.current) return;
    const rect = menuRef.current.getBoundingClientRect();
    let x = posX;
    let y = posY;

    const padding = 8;

    if (x + rect.width > window.innerWidth) {
      x = window.innerWidth - rect.width - padding;
    }
    if (y + rect.height > window.innerHeight) {
      y = window.innerHeight - rect.height - padding;
    }

    const clampedX = Math.max(padding, x);
    const clampedY = Math.max(padding, y);
    setAdjustedPosition((current) => {
      if (current && current.x === clampedX && current.y === clampedY) {
        return current;
      }
      return { x: clampedX, y: clampedY };
    });
  }, [posX, posY]);

  const isMeasuring = adjustedPosition === null;
  const renderPos = adjustedPosition || position;

  return (
    <div
      ref={menuRef}
      className={`fixed z-[80] rounded-lg border border-glass-border bg-glass-bg p-1 shadow-floating transition-opacity duration-150 ${
        isMeasuring ? 'opacity-0' : 'opacity-100'
      }`}
      style={{
        left: renderPos.x,
        top: renderPos.y,
        minWidth: 204,
      }}
    >
      {items.map((item) => (
        <div
          key={`${item.label}-${item.title ?? ''}-${item.icon ?? ''}-${item.separator ? 'sep' : 'item'}`}
        >
          {item.separator && <div className="my-1 h-px bg-outline" />}
          <button
            type="button"
            disabled={item.disabled}
            title={item.title}
            className={`group flex h-8 w-full items-center gap-2.5 rounded-md px-2.5 text-left text-xs font-medium transition-colors ${
              item.disabled
                ? 'cursor-not-allowed opacity-40'
                : item.variant === 'danger'
                  ? 'hover:bg-status-down/10'
                  : 'hover:bg-surface-container-high'
            }`}
            onClick={(e) => {
              e.stopPropagation();
              if (!item.disabled) {
                item.onClick();
                onClose();
              }
            }}
          >
            {item.icon && (
              <MaterialIcon
                name={item.icon}
                size={16}
                className={
                  item.variant === 'danger'
                    ? 'text-critical'
                    : 'text-on-bg-muted transition-colors group-hover:text-on-bg'
                }
              />
            )}
            <span
              className={item.variant === 'danger' ? 'font-semibold text-critical' : 'text-on-bg'}
            >
              {item.label}
            </span>
          </button>
        </div>
      ))}
    </div>
  );
}
