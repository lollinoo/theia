/**
 * Catches render and lazy-chunk failures inside a subtree and renders an accessible recovery UI.
 * Prevents single-view or post-deploy chunk errors from crashing the entire React root.
 */
import { Component, type ErrorInfo, type ReactNode } from 'react';
import { MaterialIcon } from './MaterialIcon';

/** Props contract for the reusable React ErrorBoundary component. */
export interface ErrorBoundaryProps {
  children: ReactNode;
  label?: string;
  onReset?: () => void;
  resetKey?: string | number | null;
}

interface ErrorBoundaryState {
  hasError: boolean;
  error: Error | null;
}

const CHUNK_ERROR_PATTERN =
  /Failed to fetch dynamically imported module|Importing a module script failed|Loading chunk/i;

function errorDescription(error: Error | null): string {
  if (error && CHUNK_ERROR_PATTERN.test(error.message)) {
    return 'A newer version of Theia may have been deployed or the network connection was interrupted. Retry or reload the page.';
  }
  if (error?.message) {
    return error.message;
  }
  return 'An unexpected error interrupted this view. You can retry or reload the page.';
}

/** Isolates unexpected subtree render and dynamic-import failures behind a recoverable fallback. */
export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  state: ErrorBoundaryState = {
    hasError: false,
    error: null,
  };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return {
      hasError: true,
      error,
    };
  }

  componentDidCatch(error: Error, errorInfo: ErrorInfo): void {
    const scope = this.props.label ? `ErrorBoundary(${this.props.label})` : 'ErrorBoundary';
    console.error(`[${scope}]`, error, errorInfo);
  }

  componentDidUpdate(prevProps: ErrorBoundaryProps): void {
    if (this.state.hasError && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ hasError: false, error: null });
    }
  }

  private handleRetry = (): void => {
    this.setState({ hasError: false, error: null });
    this.props.onReset?.();
  };

  private handleReload = (): void => {
    window.location.reload();
  };

  render(): ReactNode {
    if (!this.state.hasError) {
      return this.props.children;
    }

    const heading = this.props.label
      ? `Unable to display ${this.props.label}`
      : 'Something went wrong';

    return (
      <div
        role="alert"
        aria-live="assertive"
        className="flex h-full min-h-[240px] w-full items-center justify-center bg-bg px-6 py-8 text-on-bg"
      >
        <div className="w-full max-w-md rounded-xl border border-outline bg-surface p-6">
          <div className="flex items-start gap-3">
            <div className="mt-0.5 rounded-md border border-status-down-border bg-status-down-bg p-2 text-status-down">
              <MaterialIcon name="info" size={18} />
            </div>
            <div className="min-w-0 flex-1">
              <h2 className="text-base font-semibold text-on-bg">{heading}</h2>
              <p className="mt-1.5 break-words text-sm text-on-bg-secondary">
                {errorDescription(this.state.error)}
              </p>
            </div>
          </div>
          <div className="mt-5 flex flex-wrap justify-end gap-2 border-t border-outline pt-4">
            <button type="button" onClick={this.handleRetry} className="theia-button-primary">
              Retry
            </button>
            <button type="button" onClick={this.handleReload} className="theia-button-secondary">
              Reload page
            </button>
          </div>
        </div>
      </div>
    );
  }
}

export default ErrorBoundary;
