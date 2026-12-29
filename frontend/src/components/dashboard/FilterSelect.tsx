/**
 * Defines filter select behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import { type KeyboardEvent, useEffect, useId, useRef, useState } from 'react';
import { MaterialIcon } from '../MaterialIcon';

/** Describes the filter option contract used by the operations dashboard. */
export interface FilterOption {
  value: string;
  label: string;
  color?: string; // Optional accent color dot (for area options)
}

interface FilterSelectProps {
  value: string;
  onChange: (value: string) => void;
  options: FilterOption[];
  label: string; // e.g., "Status", "Type", "Area"
  defaultValue?: string; // value considered "not filtering" (default: first option's value)
}

/** Reusable custom select dropdown component matching Neon Topography design tokens. */
export function FilterSelect({ value, onChange, options, label, defaultValue }: FilterSelectProps) {
  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);
  const ref = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const listboxId = useId();
  const resolvedDefault = defaultValue ?? options[0]?.value;
  const isActive = value !== resolvedDefault;
  const selectedIndex = Math.max(
    0,
    options.findIndex((o) => o.value === value),
  );
  const selectedLabel = options.find((o) => o.value === value)?.label ?? value;

  const openMenu = (initialIndex: number) => {
    const bounded =
      options.length > 0 ? Math.max(0, Math.min(initialIndex, options.length - 1)) : 0;
    setActiveIndex(bounded);
    setOpen(true);
  };

  const selectOption = (nextValue: string) => {
    onChange(nextValue);
    setOpen(false);
    triggerRef.current?.focus();
  };

  // Close on outside click or Escape
  useEffect(() => {
    if (!open) return;
    const handleMouseDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const handleKeyDown = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener('mousedown', handleMouseDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handleMouseDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [open]);

  const moveActive = (nextIndex: number) => {
    if (options.length === 0) return;
    const wrapped = (nextIndex + options.length) % options.length;
    setActiveIndex(wrapped);
    optionRefs.current[wrapped]?.focus();
  };

  const handleTriggerKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      if (!open) {
        openMenu(selectedIndex);
      } else {
        moveActive(activeIndex + 1);
      }
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      if (!open) {
        openMenu(selectedIndex);
      } else {
        moveActive(activeIndex - 1);
      }
    } else if (event.key === 'Escape' && open) {
      event.preventDefault();
      setOpen(false);
    } else if (event.key === 'Enter' && open && options[activeIndex]) {
      event.preventDefault();
      selectOption(options[activeIndex].value);
    }
  };

  const handleOptionKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(index + 1);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(index - 1);
    } else if (event.key === 'Home') {
      event.preventDefault();
      moveActive(0);
    } else if (event.key === 'End') {
      event.preventDefault();
      moveActive(options.length - 1);
    } else if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      if (options[index]) {
        selectOption(options[index].value);
      }
    } else if (event.key === 'Escape') {
      event.preventDefault();
      setOpen(false);
      triggerRef.current?.focus();
    }
  };

  return (
    <div ref={ref} className="relative">
      <button
        ref={triggerRef}
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listboxId : undefined}
        onClick={() => {
          if (open) {
            setOpen(false);
          } else {
            openMenu(selectedIndex);
          }
        }}
        onKeyDown={handleTriggerKeyDown}
        className={`flex items-center gap-1.5 rounded-md px-2.5 py-1.5 text-xs transition-colors
          ${
            isActive
              ? 'bg-primary/15 text-primary'
              : 'bg-surface-high text-on-bg-secondary hover:text-on-bg hover:bg-elevated'
          }`}
      >
        <span className="font-medium">{label}:</span>
        <span>{selectedLabel}</span>
        <MaterialIcon
          name="expand_more"
          size={16}
          className={`transition-transform ${open ? 'rotate-180' : ''}`}
        />
      </button>
      {open && (
        <div
          id={listboxId}
          role="listbox"
          aria-label={label}
          className="absolute top-full left-0 mt-1 bg-elevated rounded-lg shadow-panel z-20 min-w-[160px] py-1"
        >
          {options.map((opt, index) => (
            <button
              key={opt.value}
              ref={(el) => {
                optionRefs.current[index] = el;
              }}
              type="button"
              role="option"
              aria-selected={opt.value === value}
              onClick={() => selectOption(opt.value)}
              onKeyDown={(event) => handleOptionKeyDown(event, index)}
              onMouseEnter={() => setActiveIndex(index)}
              className={`w-full text-left px-3 py-2 text-xs flex items-center gap-2 transition-colors
                ${
                  opt.value === value
                    ? 'text-primary bg-primary/10'
                    : index === activeIndex
                      ? 'text-on-bg bg-surface-high'
                      : 'text-on-bg-secondary hover:text-on-bg hover:bg-surface-high'
                }`}
            >
              {opt.color && (
                <span
                  className="w-2 h-2 rounded-full flex-shrink-0"
                  style={{ backgroundColor: opt.color }}
                />
              )}
              {opt.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
