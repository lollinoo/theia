/**
 * Provides theme context context state for the React application.
 * Centralizes shared lifecycle and persistence behavior behind a stable provider contract.
 */
import {
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
} from 'react';
import { safeGetStorageItem, safeSetStorageItem } from '../utils/storage';

type ThemePreference = 'dark' | 'light' | 'system';
/** Describes the resolved theme contract used by the shared React context. */
export type ResolvedTheme = 'dark' | 'light';

interface ThemeContextValue {
  theme: ThemePreference;
  resolvedTheme: ResolvedTheme;
  setTheme: (theme: ThemePreference) => void;
}

const STORAGE_KEY = 'theia-theme';

const ThemeContext = createContext<ThemeContextValue | null>(null);

// requireThemeContext preserves the hook invariant in a pure helper that tests can assert quietly.
export function requireThemeContext<T>(ctx: T | null): T {
  if (!ctx) throw new Error('useTheme must be used within ThemeProvider');
  return ctx;
}

function getSystemTheme(): ResolvedTheme {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return 'dark';
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

/** Renders the ThemeProvider component within the shared React context. */
export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setThemeState] = useState<ThemePreference>(() => {
    const stored = safeGetStorageItem(STORAGE_KEY);
    if (stored === 'dark' || stored === 'light' || stored === 'system') return stored;
    return 'system';
  });

  const [systemTheme, setSystemTheme] = useState<ResolvedTheme>(() => getSystemTheme());

  const resolvedTheme = useMemo<ResolvedTheme>(() => {
    return theme === 'system' ? systemTheme : theme;
  }, [theme, systemTheme]);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', resolvedTheme);
    document.documentElement.style.colorScheme = resolvedTheme;
  }, [resolvedTheme]);

  useEffect(() => {
    if (theme !== 'system') return;
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mql = window.matchMedia('(prefers-color-scheme: dark)');
    setSystemTheme(getSystemTheme());
    const handler = (event: MediaQueryListEvent) => {
      setSystemTheme(event.matches ? 'dark' : 'light');
    };
    mql.addEventListener('change', handler);
    return () => mql.removeEventListener('change', handler);
  }, [theme]);

  const setTheme = useCallback((newTheme: ThemePreference) => {
    setThemeState(newTheme);
    safeSetStorageItem(STORAGE_KEY, newTheme);
  }, []);

  const contextValue = useMemo(
    () => ({ theme, resolvedTheme, setTheme }),
    [theme, resolvedTheme, setTheme],
  );

  return <ThemeContext.Provider value={contextValue}>{children}</ThemeContext.Provider>;
}

/** Coordinates theme behavior for the shared React context. */
export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext);
  return requireThemeContext(ctx);
}

// Light-mode equivalents for the neon area color palette.
// Darkened for legibility against light surfaces.
const LIGHT_COLOR_MAP: Record<string, string> = {
  '#00E676': '#00804A',
  '#00e676': '#00804A',
  '#2979FF': '#1565C0',
  '#2979ff': '#1565C0',
  '#E040FB': '#9C27B0',
  '#e040fb': '#9C27B0',
  '#FFEA00': '#B8860B',
  '#ffea00': '#B8860B',
  '#FF6D00': '#D84315',
  '#ff6d00': '#D84315',
  '#00BCD4': '#00838F',
  '#00bcd4': '#00838F',
  '#FF1744': '#C62828',
  '#ff1744': '#C62828',
};

/** Adapts area color for the shared React context. */
export function adaptAreaColor(hex: string, resolvedTheme: ResolvedTheme): string {
  if (resolvedTheme === 'dark') return hex;
  return LIGHT_COLOR_MAP[hex] ?? hex;
}
