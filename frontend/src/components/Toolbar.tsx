/**
 * Renders toolbar UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { memo, type ReactNode, useEffect, useState } from 'react';
import { MaterialIcon } from './MaterialIcon';

interface ToolbarProps {
  onSearch: () => void;
  onAddDevice: () => void;
  onCreateLink: () => void;
  onAlerts: () => void;
  onToggleEditMode: () => void;
  onToggleSnapToGrid: () => void;
  editMode: boolean;
  snapToGrid: boolean;
  alertCount?: number;
}

interface ToolbarAction {
  id: string;
  label: string;
  onClick: () => void;
  icon: ReactNode;
  active?: boolean;
  pressed?: boolean;
  ariaLabel?: string;
  badgeCount?: number;
}

function ToolbarInner({
  onSearch,
  onAddDevice,
  onCreateLink,
  onAlerts,
  onToggleEditMode,
  onToggleSnapToGrid,
  editMode,
  snapToGrid,
  alertCount = 0,
}: ToolbarProps) {
  const [isMac, setIsMac] = useState(false);
  const [expanded, setExpanded] = useState(false);

  useEffect(() => {
    setIsMac(navigator.platform.toUpperCase().indexOf('MAC') >= 0);
  }, []);

  const modifier = isMac ? '⌘' : 'Ctrl';

  const snapLabel = `Snap to grid: ${snapToGrid ? 'On' : 'Off'}`;
  const snapAction: ToolbarAction = {
    id: 'snap-to-grid',
    label: snapLabel,
    ariaLabel: snapLabel,
    onClick: onToggleSnapToGrid,
    active: snapToGrid,
    pressed: snapToGrid,
    icon: <MaterialIcon name="grid_4x4" />,
  };
  const buttons: ToolbarAction[] = [
    {
      id: 'edit-mode',
      label: 'Edit Mode (E)',
      onClick: onToggleEditMode,
      active: editMode,
      icon: <MaterialIcon name="edit" />,
    },
    ...(editMode ? [snapAction] : []),
    {
      id: 'search',
      label: `Search (${modifier}+K)`,
      onClick: onSearch,
      icon: <MaterialIcon name="search" />,
    },
    {
      id: 'add-device',
      label: 'Add Device (A)',
      onClick: onAddDevice,
      icon: <MaterialIcon name="add" />,
    },
    {
      id: 'create-link',
      label: 'Create Link (L)',
      onClick: onCreateLink,
      icon: <MaterialIcon name="link" />,
    },
    {
      id: 'alerts',
      label: 'Alerts',
      onClick: onAlerts,
      icon: <MaterialIcon name="notifications" />,
      badgeCount: alertCount,
    },
  ];

  return (
    <div className="absolute right-4 top-4 z-10 flex flex-col gap-0.5 rounded-lg border border-outline bg-surface p-1 shadow-floating transition-colors duration-150">
      <button
        type="button"
        aria-label={expanded ? 'Hide canvas tools' : 'Show canvas tools'}
        aria-expanded={expanded}
        onClick={() => setExpanded((current) => !current)}
        title={expanded ? 'Hide canvas tools' : 'Show canvas tools'}
        className="relative flex h-9 w-9 items-center justify-center rounded-md border border-transparent text-on-bg-secondary transition-colors duration-150 hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring sm:hidden"
      >
        <MaterialIcon name={expanded ? 'close' : 'build'} />
        {alertCount > 0 && !expanded && (
          <span className="absolute -right-1 -top-1 flex h-4 min-w-[16px] items-center justify-center rounded-full bg-status-down px-1 font-mono text-[9px] font-bold text-white">
            {alertCount > 99 ? '99+' : alertCount}
          </span>
        )}
      </button>

      {buttons.map((btn) => (
        <button
          key={btn.id}
          type="button"
          className={`relative ${expanded ? 'flex' : 'hidden sm:flex'} h-9 w-9 items-center justify-center rounded-md border transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${'active' in btn && btn.active ? 'border-primary-border bg-primary-soft text-primary' : 'border-transparent text-on-bg-secondary hover:bg-surface-container-high hover:text-on-bg'}`}
          onClick={btn.onClick}
          title={btn.label}
          aria-label={btn.ariaLabel}
          aria-pressed={btn.pressed}
        >
          {btn.icon}
          {btn.badgeCount !== undefined && btn.badgeCount > 0 && (
            <span className="absolute -right-1 -top-1 flex h-4 min-w-[16px] items-center justify-center rounded-full bg-status-down px-1 font-mono text-[9px] leading-none font-bold text-white">
              {btn.badgeCount > 99 ? '99+' : btn.badgeCount}
            </span>
          )}
        </button>
      ))}
    </div>
  );
}

/** Renders the Toolbar component within the UI component boundary. */
export const Toolbar = memo(ToolbarInner);
