/**
 * Provides an accessible hairline tab strip with full roving keyboard navigation (ArrowLeft/Right/Home/End).
 */
import { type KeyboardEvent, useRef } from 'react';

export interface TabOption<T extends string = string> {
  id: T;
  label: string;
  badge?: string | number;
}

export interface TabsProps<T extends string = string> {
  tabs: ReadonlyArray<TabOption<T>>;
  activeId: T;
  onChange: (id: T) => void;
  ariaLabel: string;
  className?: string;
}

/** Renders a keyboard-accessible hairline tab strip. */
export function Tabs<T extends string = string>({
  tabs,
  activeId,
  onChange,
  ariaLabel,
  className = '',
}: TabsProps<T>) {
  const buttonRefs = useRef<Array<HTMLButtonElement | null>>([]);

  const handleKeyDown = (index: number, event: KeyboardEvent<HTMLButtonElement>) => {
    if (tabs.length === 0) return;
    let nextIndex: number | null = null;

    switch (event.key) {
      case 'ArrowRight':
        nextIndex = (index + 1) % tabs.length;
        break;
      case 'ArrowLeft':
        nextIndex = (index - 1 + tabs.length) % tabs.length;
        break;
      case 'Home':
        nextIndex = 0;
        break;
      case 'End':
        nextIndex = tabs.length - 1;
        break;
      default:
        return;
    }

    event.preventDefault();
    const target = tabs[nextIndex];
    if (target) {
      onChange(target.id);
      buttonRefs.current[nextIndex]?.focus();
    }
  };

  return (
    <div
      role="tablist"
      aria-label={ariaLabel}
      className={`flex items-center gap-1 overflow-x-auto border-b border-outline ${className}`.trim()}
    >
      {tabs.map((tab, index) => {
        const selected = tab.id === activeId;
        return (
          <button
            key={tab.id}
            ref={(element) => {
              buttonRefs.current[index] = element;
            }}
            type="button"
            role="tab"
            aria-selected={selected}
            tabIndex={selected ? 0 : -1}
            onClick={() => onChange(tab.id)}
            onKeyDown={(event) => handleKeyDown(index, event)}
            className={`relative -mb-px inline-flex items-center gap-2 border-b-2 px-3.5 py-2.5 text-sm whitespace-nowrap transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-inset ${
              selected
                ? 'border-primary font-semibold text-on-bg'
                : 'border-transparent font-medium text-on-bg-secondary hover:border-outline-strong hover:text-on-bg'
            }`}
          >
            <span>{tab.label}</span>
            {tab.badge !== undefined && (
              <span className="rounded border border-outline bg-surface-container px-1.5 py-0.5 font-mono text-[11px] theia-tabular text-on-bg-secondary">
                {tab.badge}
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
}
