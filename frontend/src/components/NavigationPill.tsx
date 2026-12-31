/**
 * Renders the Pine Spec Sheet global workspace navigation shell:
 * - Committed Deep-Pine Left Rail (56px fixed on lg+ desktop, top brand strip on mobile/tablet)
 *   carrying the preserved Theia hexagonal mark and primary view navigation.
 * - Docked 48px Top Context Bar housing the MapSelector, map-local Area territory controls,
 *   live color-blind-safe fleet status strip, and account menu.
 */
import {
  memo,
  type KeyboardEvent as ReactKeyboardEvent,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import type { ActiveView } from '../App';
import { adaptAreaColor, useTheme } from '../contexts/ThemeContext';
import type { Area, CanvasMap } from '../types/api';
import { MapSelector } from './MapSelector';
import { MaterialIcon } from './MaterialIcon';
import { StatusGlyph } from './ui/Badge';

export interface FleetHealthSummary {
  up: number;
  probing: number;
  warning: number;
  down: number;
  total: number;
}

interface NavigationPillProps {
  activeView: ActiveView;
  selectedAreaId: string | null;
  selectedMapId: string | null;
  selectedMapName: string;
  maps: CanvasMap[];
  areas: Area[];
  fleetHealth?: FleetHealthSummary;
  alertCount?: number;
  onQuickSearch?: () => void;
  onQuickAlerts?: () => void;
  canViewMonitoring?: boolean;
  canViewAdmin?: boolean;
  canViewSettings?: boolean;
  userLabel?: string;
  onViewChange: (view: ActiveView) => void;
  onAreaSelect: (areaId: string | null) => void;
  onMapSelect: (map: CanvasMap) => void;
  onManageMaps: () => void;
  onLogout: () => void;
}

export const NavigationPill = memo(function NavigationPill({
  activeView,
  selectedAreaId,
  selectedMapId,
  selectedMapName,
  maps,
  areas,
  fleetHealth,
  alertCount = 0,
  onQuickSearch,
  onQuickAlerts,
  canViewMonitoring = true,
  canViewAdmin = false,
  canViewSettings = false,
  userLabel = 'User',
  onViewChange,
  onAreaSelect,
  onMapSelect,
  onManageMaps,
  onLogout,
}: NavigationPillProps) {
  const areaScrollerRef = useRef<HTMLDivElement>(null);
  const areaScrollUpdateTimerRef = useRef<number | null>(null);
  const [areaScrollState, setAreaScrollState] = useState({
    hasOverflow: false,
    canScrollLeft: false,
    canScrollRight: false,
  });
  const [areaOverflowOpen, setAreaOverflowOpen] = useState(false);
  const areaOverflowRef = useRef<HTMLDivElement | null>(null);
  const areaOverflowTriggerRef = useRef<HTMLButtonElement | null>(null);
  const areaOverflowOptionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const wasAreaOverflowVisibleRef = useRef(false);
  const prevSelectedMapIdRef = useRef(selectedMapId);
  const [userMenuOpen, setUserMenuOpen] = useState(false);
  const userMenuRef = useRef<HTMLDivElement | null>(null);
  const userMenuTriggerRef = useRef<HTMLButtonElement | null>(null);
  const userMenuListRef = useRef<HTMLDivElement | null>(null);
  const wasUserMenuOpenRef = useRef(false);
  const { resolvedTheme, setTheme } = useTheme();

  const toggleTheme = () => {
    setTheme(resolvedTheme === 'dark' ? 'light' : 'dark');
  };

  const isCanvas = activeView === 'canvas';
  const isHub = activeView === 'hub';
  const isTopologyContextView = activeView === 'canvas' || activeView === 'dashboard';
  const isAllAreas = isTopologyContextView && selectedAreaId === null;
  const isDashboard = activeView === 'dashboard';
  const isMonitoring = activeView === 'monitoring';
  const isAdmin = activeView === 'admin';
  const isSettings = activeView === 'settings';
  const normalizedUserLabel = userLabel.trim() || 'User';
  const userInitial = normalizedUserLabel[0]?.toUpperCase() ?? 'U';
  const maxInlineAreas = 3;
  const { inlineAreas, overflowAreas } = useMemo(
    () => ({
      inlineAreas: areas.slice(0, maxInlineAreas),
      overflowAreas: areas.slice(maxInlineAreas),
    }),
    [areas],
  );
  const isAreaOverflowVisible = areaOverflowOpen && overflowAreas.length > 0;

  const closeAreaOverflow = useCallback((restoreFocus = false) => {
    setAreaOverflowOpen(false);
    if (restoreFocus) {
      areaOverflowTriggerRef.current?.focus();
    }
  }, []);

  const focusAreaOverflowOption = useCallback((index: number) => {
    areaOverflowOptionRefs.current[index]?.focus();
  }, []);

  const closeUserMenu = useCallback((restoreFocus = false) => {
    setUserMenuOpen(false);
    if (restoreFocus) {
      userMenuTriggerRef.current?.focus();
    }
  }, []);

  const getUserMenuItems = useCallback(
    () =>
      Array.from(
        userMenuListRef.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]') ?? [],
      ),
    [],
  );

  const updateAreaScrollState = useCallback(() => {
    const scroller = areaScrollerRef.current;
    if (!scroller) {
      setAreaScrollState({
        hasOverflow: false,
        canScrollLeft: false,
        canScrollRight: false,
      });
      return;
    }

    const maxScrollLeft = Math.max(0, scroller.scrollWidth - scroller.clientWidth);
    const nextState = {
      hasOverflow: maxScrollLeft > 1,
      canScrollLeft: scroller.scrollLeft > 1,
      canScrollRight: scroller.scrollLeft < maxScrollLeft - 1,
    };
    setAreaScrollState((current) => {
      if (
        current.hasOverflow === nextState.hasOverflow &&
        current.canScrollLeft === nextState.canScrollLeft &&
        current.canScrollRight === nextState.canScrollRight
      ) {
        return current;
      }
      return nextState;
    });
  }, []);

  useEffect(() => {
    const scroller = areaScrollerRef.current;
    if (!scroller) return;

    scroller.addEventListener('scroll', updateAreaScrollState, {
      passive: true,
    });
    window.addEventListener('resize', updateAreaScrollState);
    const resizeObserver =
      typeof ResizeObserver !== 'undefined' ? new ResizeObserver(updateAreaScrollState) : null;
    resizeObserver?.observe(scroller);

    return () => {
      scroller.removeEventListener('scroll', updateAreaScrollState);
      window.removeEventListener('resize', updateAreaScrollState);
      resizeObserver?.disconnect();
      if (areaScrollUpdateTimerRef.current !== null) {
        window.clearTimeout(areaScrollUpdateTimerRef.current);
        areaScrollUpdateTimerRef.current = null;
      }
    };
  }, [updateAreaScrollState]);

  useEffect(() => {
    void inlineAreas;
    void overflowAreas.length;
    updateAreaScrollState();
  }, [inlineAreas, overflowAreas.length, updateAreaScrollState]);

  useEffect(() => {
    if (overflowAreas.length === 0) {
      setAreaOverflowOpen(false);
    }
  }, [overflowAreas.length]);

  useEffect(() => {
    if (prevSelectedMapIdRef.current !== selectedMapId) {
      prevSelectedMapIdRef.current = selectedMapId;
      setAreaOverflowOpen(false);
    }
  }, [selectedMapId]);

  const scrollAreaSelector = useCallback(
    (direction: -1 | 1) => {
      const scroller = areaScrollerRef.current;
      if (!scroller) return;
      scroller.scrollBy({
        left: direction * Math.round(Math.max(144, scroller.clientWidth * 0.65)),
        behavior: 'smooth',
      });
      if (areaScrollUpdateTimerRef.current !== null) {
        window.clearTimeout(areaScrollUpdateTimerRef.current);
      }
      areaScrollUpdateTimerRef.current = window.setTimeout(() => {
        areaScrollUpdateTimerRef.current = null;
        updateAreaScrollState();
      }, 180);
    },
    [updateAreaScrollState],
  );

  useEffect(() => {
    if (!isAreaOverflowVisible) return;

    const container = areaOverflowRef.current;
    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target;
      if (!(target instanceof Node) || !container?.contains(target)) {
        closeAreaOverflow(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        closeAreaOverflow(true);
      }
    };
    const handleFocusOut = (event: FocusEvent) => {
      const nextTarget = event.relatedTarget;
      if (nextTarget instanceof Node && !container?.contains(nextTarget)) {
        closeAreaOverflow(false);
      }
    };

    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    container?.addEventListener('focusout', handleFocusOut);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
      container?.removeEventListener('focusout', handleFocusOut);
    };
  }, [isAreaOverflowVisible, closeAreaOverflow]);

  useEffect(() => {
    if (isAreaOverflowVisible && !wasAreaOverflowVisibleRef.current) {
      const activeIndex = overflowAreas.findIndex(
        (area) => isTopologyContextView && selectedAreaId === area.id,
      );
      focusAreaOverflowOption(activeIndex >= 0 ? activeIndex : 0);
    }
    wasAreaOverflowVisibleRef.current = isAreaOverflowVisible;
  }, [
    isAreaOverflowVisible,
    isTopologyContextView,
    overflowAreas,
    selectedAreaId,
    focusAreaOverflowOption,
  ]);

  useEffect(() => {
    if (!userMenuOpen) return;

    const container = userMenuRef.current;
    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target;
      if (!(target instanceof Node) || !container?.contains(target)) {
        closeUserMenu(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        closeUserMenu(true);
      }
    };
    const handleFocusOut = (event: FocusEvent) => {
      const nextTarget = event.relatedTarget;
      if (nextTarget instanceof Node && !container?.contains(nextTarget)) {
        closeUserMenu(false);
      }
    };

    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    container?.addEventListener('focusout', handleFocusOut);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
      container?.removeEventListener('focusout', handleFocusOut);
    };
  }, [userMenuOpen, closeUserMenu]);

  useEffect(() => {
    if (userMenuOpen && !wasUserMenuOpenRef.current) {
      getUserMenuItems()[0]?.focus();
    }
    wasUserMenuOpenRef.current = userMenuOpen;
  }, [userMenuOpen, getUserMenuItems]);

  const handleUserMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const items = getUserMenuItems();
    if (items.length === 0) return;

    const activeElement = document.activeElement;
    const currentIndex =
      activeElement instanceof HTMLButtonElement ? items.indexOf(activeElement) : -1;
    switch (event.key) {
      case 'ArrowDown':
        event.preventDefault();
        items[currentIndex < 0 ? 0 : Math.min(currentIndex + 1, items.length - 1)]?.focus();
        break;
      case 'ArrowUp':
        event.preventDefault();
        items[currentIndex < 0 ? items.length - 1 : Math.max(currentIndex - 1, 0)]?.focus();
        break;
      case 'Home':
        event.preventDefault();
        items[0]?.focus();
        break;
      case 'End':
        event.preventDefault();
        items[items.length - 1]?.focus();
        break;
      case 'Escape':
        event.preventDefault();
        event.stopPropagation();
        closeUserMenu(true);
        break;
    }
  };

  const handleThemeMenuClick = () => {
    toggleTheme();
    closeUserMenu(false);
  };

  const handleAdminAreaMenuClick = () => {
    if (!canViewAdmin) return;
    closeUserMenu(false);
    onViewChange('admin');
  };

  const handleSettingsMenuClick = () => {
    if (!canViewSettings) return;
    closeUserMenu(false);
    onViewChange('settings');
  };

  const handleLogoutMenuClick = () => {
    closeUserMenu(false);
    onLogout();
  };

  const railNavItemClass = (active: boolean) =>
    `h-9 w-9 items-center justify-center rounded-md border transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-rail-accent focus-visible:ring-offset-2 focus-visible:ring-offset-rail-bg lg:h-10 lg:w-10 ${
      active
        ? 'border-rail-accent bg-rail-active text-rail-ink'
        : 'border-transparent text-rail-ink-muted hover:border-rail-border hover:bg-rail-surface hover:text-rail-ink'
    }`;

  return (
    <header
      data-testid="workspace-shell-nav"
      className="relative z-30 shrink-0 border-b border-outline bg-surface text-on-bg"
    >
      {/* Committed Deep-Pine Rail (fixed 56px left rail on lg+, top brand strip on mobile/tablet) */}
      <nav
        aria-label="Primary workspace navigation"
        className="flex h-11 items-center justify-between gap-2 border-b border-rail-border bg-rail-bg px-3 text-rail-ink lg:fixed lg:inset-y-0 lg:left-0 lg:z-30 lg:h-auto lg:w-14 lg:flex-col lg:justify-start lg:gap-2 lg:border-b-0 lg:border-r lg:px-0 lg:py-3"
      >
        <div className="flex items-center gap-2 lg:flex-col lg:gap-2">
          <button
            type="button"
            onClick={() => onViewChange('canvas')}
            aria-label="Topology Canvas"
            aria-current={isCanvas ? 'page' : undefined}
            title="Topology Canvas"
            className={`inline-flex items-center gap-2 rounded-md border px-1.5 py-1 transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-rail-accent focus-visible:ring-offset-2 focus-visible:ring-offset-rail-bg lg:h-10 lg:w-10 lg:justify-center lg:border-transparent lg:bg-transparent lg:p-0 lg:hover:border-rail-border lg:hover:bg-rail-surface ${
              isCanvas
                ? 'border-rail-accent bg-rail-active text-rail-ink'
                : 'border-transparent text-rail-ink hover:border-rail-border hover:bg-rail-surface'
            }`}
          >
            <img
              src="/branding/theia-icon.png"
              alt=""
              width={24}
              height={24}
              className="h-6 w-6 shrink-0"
            />
            <span className="text-xs font-bold text-rail-ink lg:sr-only">THEIA</span>
          </button>

          <div className="hidden h-px w-7 bg-rail-border lg:block" />
        </div>

        <div className="flex items-center gap-1 lg:flex-col lg:gap-1.5">
          <button
            type="button"
            onClick={() => onViewChange('canvas')}
            aria-label="Live Topology Map"
            title="Live Topology Map"
            className={`hidden lg:inline-flex ${railNavItemClass(isCanvas)}`}
          >
            <MaterialIcon name="account_tree" size={20} />
          </button>

          <button
            type="button"
            onClick={() => onViewChange('hub')}
            aria-label="Topology Hub"
            aria-current={isHub ? 'page' : undefined}
            title="Topology Hub"
            className={`inline-flex ${railNavItemClass(isHub)}`}
          >
            <MaterialIcon name="hub" size={20} />
          </button>

          <button
            type="button"
            onClick={() => onViewChange('dashboard')}
            aria-label="Devices Dashboard"
            aria-current={isDashboard ? 'page' : undefined}
            title="Devices"
            className={`inline-flex ${railNavItemClass(isDashboard)}`}
          >
            <MaterialIcon name="devices" size={20} />
          </button>

          {canViewMonitoring && (
            <button
              type="button"
              onClick={() => onViewChange('monitoring')}
              aria-label="Monitoring"
              aria-current={isMonitoring ? 'page' : undefined}
              title="Monitoring"
              className={`inline-flex ${railNavItemClass(isMonitoring)}`}
            >
              <MaterialIcon name="speed" size={20} />
            </button>
          )}
        </div>
      </nav>

      {/* Docked 48px Top Context Bar */}
      <div className="flex min-h-12 flex-wrap items-center justify-between gap-2 px-3 py-1.5 sm:flex-nowrap sm:px-4 lg:h-12 lg:py-0">
        {/* Desktop brand wordmark + Map & Area Context Controls */}
        <div
          data-testid="mobile-map-area-controls"
          className="flex w-full min-w-0 flex-1 items-center gap-2 sm:w-auto"
        >
          <MapSelector
            maps={maps}
            selectedMapId={selectedMapId}
            selectedMapName={selectedMapName}
            onSelectMap={onMapSelect}
            onManageMaps={onManageMaps}
            placement="inline"
          />

          <select
            aria-label="Area selector"
            value={selectedAreaId ?? '__all__'}
            onChange={(event) =>
              onAreaSelect(event.target.value === '__all__' ? null : event.target.value)
            }
            className="h-8 min-w-0 flex-1 rounded-md border border-outline bg-surface-container px-2.5 text-xs font-medium text-on-bg outline-none transition-colors hover:border-outline-strong focus:border-primary focus:ring-2 focus:ring-focus-ring sm:hidden"
          >
            <option value="__all__">All areas</option>
            {areas.map((area) => (
              <option key={area.id} value={area.id}>
                {area.name}
              </option>
            ))}
          </select>

          <div
            ref={areaOverflowRef}
            data-testid="desktop-area-selector"
            className="relative hidden flex-1 max-w-[min(42rem,52vw)] min-w-0 items-center gap-1 sm:flex"
          >
            {areaScrollState.hasOverflow && (
              <button
                type="button"
                aria-label="Scroll areas left"
                disabled={!areaScrollState.canScrollLeft}
                onClick={() => scrollAreaSelector(-1)}
                className="inline-flex h-7 w-7 flex-none items-center justify-center rounded-md border border-outline bg-surface-container text-on-bg-secondary transition-colors hover:border-outline-strong hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring disabled:pointer-events-none disabled:opacity-35"
              >
                <span
                  aria-hidden="true"
                  className="h-1.5 w-1.5 rotate-45 border-b-2 border-l-2 border-current"
                />
              </button>
            )}
            <div
              ref={areaScrollerRef}
              data-testid="desktop-area-selector-scroll"
              className="topology-scrollbar-none flex min-w-0 flex-1 items-center gap-1 overflow-x-auto scroll-smooth"
            >
              <button
                type="button"
                onClick={() => onAreaSelect(null)}
                className={`inline-flex h-8 shrink-0 items-center rounded-md border px-2.5 text-xs whitespace-nowrap transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                  isAllAreas
                    ? 'border-outline-strong bg-surface-container-high font-semibold text-on-bg'
                    : 'border-transparent font-medium text-on-bg-secondary hover:bg-surface-container hover:text-on-bg'
                }`}
              >
                All areas
              </button>

              {inlineAreas.map((area) => {
                const isActive = isTopologyContextView && selectedAreaId === area.id;
                const areaColor = adaptAreaColor(area.color, resolvedTheme);
                return (
                  <button
                    key={area.id}
                    type="button"
                    onClick={() => onAreaSelect(area.id)}
                    className={`flex h-8 items-center gap-1.5 rounded-md border px-2.5 text-xs whitespace-nowrap transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                      isActive
                        ? 'border-outline-strong bg-surface-container-high font-semibold text-on-bg'
                        : 'border-transparent font-medium text-on-bg-secondary hover:bg-surface-container hover:text-on-bg'
                    }`}
                  >
                    <span
                      aria-hidden="true"
                      className="h-2 w-2 shrink-0 rounded-[2px]"
                      style={{ backgroundColor: areaColor }}
                    />
                    {area.name}
                  </button>
                );
              })}

              {overflowAreas.length > 0 && (
                <button
                  ref={areaOverflowTriggerRef}
                  type="button"
                  aria-label={`More ${overflowAreas.length} ${
                    overflowAreas.length === 1 ? 'area' : 'areas'
                  }`}
                  aria-haspopup="listbox"
                  aria-expanded={isAreaOverflowVisible}
                  onClick={() => setAreaOverflowOpen((current) => !current)}
                  onKeyDown={(event) => {
                    if (
                      !isAreaOverflowVisible &&
                      (event.key === 'ArrowDown' || event.key === 'ArrowUp')
                    ) {
                      event.preventDefault();
                      setAreaOverflowOpen(true);
                    }
                  }}
                  className="flex h-8 items-center gap-1 rounded-md border border-outline bg-surface-container px-2.5 text-xs font-medium whitespace-nowrap text-on-bg-secondary transition-colors hover:border-outline-strong hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                >
                  More {overflowAreas.length}
                  <MaterialIcon
                    name={isAreaOverflowVisible ? 'expand_less' : 'expand_more'}
                    size={16}
                  />
                </button>
              )}
            </div>

            {areaScrollState.hasOverflow && (
              <button
                type="button"
                aria-label="Scroll areas right"
                disabled={!areaScrollState.canScrollRight}
                onClick={() => scrollAreaSelector(1)}
                className="inline-flex h-7 w-7 flex-none items-center justify-center rounded-md border border-outline bg-surface-container text-on-bg-secondary transition-colors hover:border-outline-strong hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring disabled:pointer-events-none disabled:opacity-35"
              >
                <span
                  aria-hidden="true"
                  className="h-1.5 w-1.5 rotate-45 border-t-2 border-r-2 border-current"
                />
              </button>
            )}

            {isAreaOverflowVisible && (
              <div className="absolute right-0 top-full z-40 mt-1.5 w-[min(14rem,calc(100vw-2rem))] overflow-hidden rounded-lg border border-outline-strong bg-elevated p-1 shadow-floating">
                <div role="listbox" aria-label="More map areas" tabIndex={-1}>
                  {overflowAreas.map((area, index) => {
                    const isActive = isTopologyContextView && selectedAreaId === area.id;
                    const areaColor = adaptAreaColor(area.color, resolvedTheme);
                    return (
                      <button
                        key={area.id}
                        ref={(element) => {
                          areaOverflowOptionRefs.current[index] = element;
                        }}
                        type="button"
                        role="option"
                        aria-selected={isActive}
                        tabIndex={-1}
                        onClick={() => {
                          closeAreaOverflow(true);
                          onAreaSelect(area.id);
                        }}
                        onKeyDown={(event) => {
                          switch (event.key) {
                            case 'ArrowDown':
                              event.preventDefault();
                              focusAreaOverflowOption(
                                Math.min(index + 1, overflowAreas.length - 1),
                              );
                              break;
                            case 'ArrowUp':
                              event.preventDefault();
                              focusAreaOverflowOption(Math.max(index - 1, 0));
                              break;
                            case 'Home':
                              event.preventDefault();
                              focusAreaOverflowOption(0);
                              break;
                            case 'End':
                              event.preventDefault();
                              focusAreaOverflowOption(overflowAreas.length - 1);
                              break;
                            case 'Enter':
                            case ' ':
                              event.preventDefault();
                              closeAreaOverflow(true);
                              onAreaSelect(area.id);
                              break;
                            case 'Escape':
                              event.preventDefault();
                              event.stopPropagation();
                              closeAreaOverflow(true);
                              break;
                          }
                        }}
                        className={`flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-xs transition-colors hover:bg-surface-container focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                          isActive ? 'font-semibold text-primary' : 'text-on-bg'
                        }`}
                      >
                        <span
                          aria-hidden="true"
                          className="h-2 w-2 flex-none rounded-[2px]"
                          style={{ backgroundColor: areaColor }}
                        />
                        <span className="min-w-0 flex-1 truncate">{area.name}</span>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}
          </div>
        </div>

        {/* Right Zone: Live Fleet Health Strip + Quick Search/Alerts + User Account Menu */}
        <div className="flex shrink-0 items-center gap-2">
          {fleetHealth && fleetHealth.total > 0 && (
            <output
              aria-label="Live fleet health summary"
              className="hidden items-center gap-2 rounded-md border border-outline bg-surface-container px-2.5 py-1 font-mono text-[11px] theia-tabular md:flex"
            >
              <span className="inline-flex items-center gap-1 text-status-up" title="Devices up">
                <StatusGlyph status="up" size={9} />
                {fleetHealth.up}
              </span>
              {fleetHealth.probing > 0 && (
                <span
                  className="inline-flex items-center gap-1 text-status-probing"
                  title="Devices probing"
                >
                  <StatusGlyph status="probing" size={9} />
                  {fleetHealth.probing}
                </span>
              )}
              {fleetHealth.warning > 0 && (
                <span
                  className="inline-flex items-center gap-1 text-warning"
                  title="Devices degraded"
                >
                  <StatusGlyph status="warning" size={9} />
                  {fleetHealth.warning}
                </span>
              )}
              {fleetHealth.down > 0 && (
                <span
                  className="inline-flex items-center gap-1 font-semibold text-status-down"
                  title="Devices down or critical"
                >
                  <StatusGlyph status="down" size={9} />
                  {fleetHealth.down}
                </span>
              )}
            </output>
          )}

          {onQuickSearch && (
            <button
              type="button"
              onClick={onQuickSearch}
              aria-label="Quick search"
              title="Search devices (Ctrl+K)"
              className="hidden h-8 items-center gap-1.5 rounded-md border border-outline bg-surface-container px-2.5 text-xs font-medium text-on-bg-secondary transition-colors hover:border-outline-strong hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring xl:inline-flex"
            >
              <MaterialIcon name="search" size={15} />
              <span>Search</span>
              <kbd className="rounded border border-outline bg-surface px-1 py-0.5 font-mono text-[11px] leading-none text-on-bg-muted">
                Ctrl+K
              </kbd>
            </button>
          )}

          {onQuickAlerts && (
            <button
              type="button"
              onClick={onQuickAlerts}
              aria-label={
                alertCount > 0 ? `Operational alerts (${alertCount})` : 'Operational alerts'
              }
              title="Operational alerts"
              className="relative hidden h-8 items-center gap-1.5 rounded-md border border-outline bg-surface-container px-2 text-xs font-medium text-on-bg-secondary transition-colors hover:border-outline-strong hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring sm:inline-flex"
            >
              <MaterialIcon name="notifications" size={16} />
              {alertCount > 0 && (
                <span className="font-mono text-[11px] font-semibold theia-tabular text-status-down">
                  {alertCount > 99 ? '99+' : alertCount}
                </span>
              )}
            </button>
          )}

          <div ref={userMenuRef} className="relative">
            <button
              ref={userMenuTriggerRef}
              type="button"
              aria-haspopup="menu"
              aria-expanded={userMenuOpen}
              aria-label={`User menu for ${normalizedUserLabel}`}
              title="User menu"
              onClick={() => setUserMenuOpen((current) => !current)}
              onKeyDown={(event) => {
                if (!userMenuOpen && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
                  event.preventDefault();
                  setUserMenuOpen(true);
                }
              }}
              className={`flex h-8 max-w-[14rem] items-center gap-2 rounded-md border px-2.5 text-left text-xs transition-colors hover:border-outline-strong hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring ${
                isAdmin || isSettings
                  ? 'border-outline-strong bg-surface-container-high font-semibold text-on-bg'
                  : 'border-outline bg-surface-container font-medium text-on-bg-secondary'
              }`}
            >
              <span
                aria-hidden="true"
                className="flex h-5 w-5 flex-none items-center justify-center rounded bg-rail-bg text-[11px] font-semibold text-rail-ink"
              >
                {userInitial}
              </span>
              <span className="hidden max-w-[10rem] truncate text-left sm:block">
                {normalizedUserLabel}
              </span>
              <MaterialIcon name={userMenuOpen ? 'expand_less' : 'expand_more'} size={16} />
            </button>

            {userMenuOpen && (
              <div className="absolute right-0 top-full z-40 mt-1.5 w-[min(14rem,calc(100vw-2rem))] overflow-hidden rounded-lg border border-outline-strong bg-elevated p-1 shadow-floating">
                <div
                  ref={userMenuListRef}
                  role="menu"
                  aria-label="User actions"
                  tabIndex={-1}
                  onKeyDown={handleUserMenuKeyDown}
                >
                  {canViewAdmin && (
                    <button
                      type="button"
                      role="menuitem"
                      tabIndex={-1}
                      onClick={handleAdminAreaMenuClick}
                      className="flex w-full items-center gap-2 rounded-md px-2.5 py-2 text-left text-xs font-medium text-on-bg transition-colors hover:bg-surface-container focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                    >
                      <MaterialIcon name="admin_panel_settings" size={16} />
                      <span className="min-w-0 flex-1 truncate">Admin Area</span>
                    </button>
                  )}
                  {canViewSettings && (
                    <button
                      type="button"
                      role="menuitem"
                      tabIndex={-1}
                      onClick={handleSettingsMenuClick}
                      className="flex w-full items-center gap-2 rounded-md px-2.5 py-2 text-left text-xs font-medium text-on-bg transition-colors hover:bg-surface-container focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                    >
                      <MaterialIcon name="settings" size={16} />
                      <span className="min-w-0 flex-1 truncate">Settings</span>
                    </button>
                  )}
                  <button
                    type="button"
                    role="menuitem"
                    tabIndex={-1}
                    onClick={handleThemeMenuClick}
                    className="flex w-full items-center gap-2 rounded-md px-2.5 py-2 text-left text-xs font-medium text-on-bg transition-colors hover:bg-surface-container focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                  >
                    <MaterialIcon
                      name={resolvedTheme === 'dark' ? 'light_mode' : 'dark_mode'}
                      size={16}
                    />
                    <span className="min-w-0 flex-1 truncate">
                      {resolvedTheme === 'dark' ? 'Light mode' : 'Dark mode'}
                    </span>
                  </button>
                  <div className="my-1 h-px bg-outline" />
                  <button
                    type="button"
                    role="menuitem"
                    tabIndex={-1}
                    onClick={handleLogoutMenuClick}
                    className="flex w-full items-center gap-2 rounded-md px-2.5 py-2 text-left text-xs font-medium text-critical transition-colors hover:bg-status-down/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                  >
                    <MaterialIcon name="logout" size={16} />
                    <span className="min-w-0 flex-1 truncate">Logout</span>
                  </button>
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    </header>
  );
});

export default NavigationPill;
