/**
 * Boots the React application and attaches global providers to the root DOM node.
 * Keeps application-wide initialization separate from feature modules and defers loading App
 * until authentication succeeds so unauthenticated users do not download the canvas bundle.
 */
import React, { lazy, Suspense } from 'react';
import ReactDOM from 'react-dom/client';
import { AuthGate } from './components/AuthGate';
import { ErrorBoundary } from './components/ErrorBoundary';
import { AuthProvider } from './contexts/AuthContext';
import { ThemeProvider } from './contexts/ThemeContext';
import './index.css';

const App = lazy(() => import('./App'));

function AppLoadingFallback() {
  return (
    <div
      role="status"
      aria-live="polite"
      className="flex h-screen w-screen items-center justify-center bg-bg text-on-bg"
    >
      <div className="text-sm text-on-bg-secondary">Loading workspace</div>
    </div>
  );
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ThemeProvider>
      <ErrorBoundary label="application">
        <AuthProvider>
          <AuthGate>
            <ErrorBoundary label="workspace">
              <Suspense fallback={<AppLoadingFallback />}>
                <App />
              </Suspense>
            </ErrorBoundary>
          </AuthGate>
        </AuthProvider>
      </ErrorBoundary>
    </ThemeProvider>
  </React.StrictMode>,
);
