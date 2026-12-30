/**
 * Provides standardized form primitives (Input, Select, Textarea, FormField) with uniform
 * hairline borders, focus rings, monospace tabular mode, and accessible error linkage.
 */
import type {
  InputHTMLAttributes,
  ReactNode,
  Ref,
  SelectHTMLAttributes,
  TextareaHTMLAttributes,
} from 'react';

const CONTROL_BASE =
  'w-full rounded-md border bg-surface-container text-sm text-on-bg placeholder:text-on-bg-muted outline-none transition-colors duration-150 focus:border-primary focus:ring-2 focus:ring-focus-ring disabled:cursor-not-allowed disabled:opacity-55';

function borderToneClass(hasError?: boolean): string {
  return hasError
    ? 'border-status-down focus:border-status-down focus:ring-status-down/25'
    : 'border-outline hover:border-outline-strong';
}

export interface InputProps extends InputHTMLAttributes<HTMLInputElement> {
  hasError?: boolean;
  mono?: boolean;
  ref?: Ref<HTMLInputElement>;
}

/** Renders a hairline text/number input aligned to the 36px operational control scale. */
export function Input({
  hasError = false,
  mono = false,
  className = '',
  ref,
  ...rest
}: InputProps) {
  return (
    <input
      ref={ref}
      aria-invalid={hasError || rest['aria-invalid'] || undefined}
      className={`${CONTROL_BASE} h-9 px-3 ${borderToneClass(hasError)} ${
        mono ? 'font-mono theia-tabular' : ''
      } ${className}`.trim()}
      {...rest}
    />
  );
}

export interface SelectProps extends SelectHTMLAttributes<HTMLSelectElement> {
  hasError?: boolean;
  mono?: boolean;
  ref?: Ref<HTMLSelectElement>;
}

/** Renders a hairline native select control matching Input height and focus ergonomics. */
export function Select({
  hasError = false,
  mono = false,
  className = '',
  ref,
  ...rest
}: SelectProps) {
  return (
    <select
      ref={ref}
      aria-invalid={hasError || rest['aria-invalid'] || undefined}
      className={`${CONTROL_BASE} h-9 px-3 ${borderToneClass(hasError)} ${
        mono ? 'font-mono theia-tabular' : ''
      } ${className}`.trim()}
      {...rest}
    />
  );
}

export interface TextareaProps extends TextareaHTMLAttributes<HTMLTextAreaElement> {
  hasError?: boolean;
  mono?: boolean;
  ref?: Ref<HTMLTextAreaElement>;
}

/** Renders a hairline multi-line textarea control. */
export function Textarea({
  hasError = false,
  mono = false,
  className = '',
  ref,
  ...rest
}: TextareaProps) {
  return (
    <textarea
      ref={ref}
      aria-invalid={hasError || rest['aria-invalid'] || undefined}
      className={`${CONTROL_BASE} px-3 py-2 ${borderToneClass(hasError)} ${
        mono ? 'font-mono theia-tabular' : ''
      } ${className}`.trim()}
      {...rest}
    />
  );
}

export interface FormFieldProps {
  label: string;
  htmlFor?: string;
  hint?: string;
  error?: string | null;
  required?: boolean;
  className?: string;
  children: ReactNode;
}

/** Wraps a form control with consistent label hierarchy, optional hint, and accessible error copy. */
export function FormField({
  label,
  htmlFor,
  hint,
  error,
  required = false,
  className = '',
  children,
}: FormFieldProps) {
  return (
    <div className={`flex flex-col gap-1.5 ${className}`.trim()}>
      <label htmlFor={htmlFor} className="text-xs font-medium text-on-bg-secondary">
        {label}
        {required && (
          <span aria-hidden="true" className="ml-0.5 text-status-down">
            *
          </span>
        )}
      </label>
      {children}
      {error ? (
        <p role="alert" className="text-xs font-medium text-status-down">
          {error}
        </p>
      ) : (
        hint && <p className="text-xs text-on-bg-muted">{hint}</p>
      )}
    </div>
  );
}
