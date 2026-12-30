/**
 * Provides standardized button primitives for the Theia Pine Spec Sheet design system.
 * Keeps button variants, sizing, loading states, and focus rings identical across every view.
 */
import type { ButtonHTMLAttributes, ReactNode, Ref } from 'react';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger' | 'subtle';
export type ButtonSize = 'xs' | 'sm' | 'md';

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
  leftIcon?: ReactNode;
  rightIcon?: ReactNode;
  ref?: Ref<HTMLButtonElement>;
}

const BASE_BUTTON_CLASS =
  'inline-flex items-center justify-center gap-1.5 rounded-md border leading-none font-medium whitespace-nowrap transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:pointer-events-none disabled:opacity-55';

const VARIANT_CLASSES: Record<ButtonVariant, string> = {
  primary:
    'border-primary bg-primary text-on-primary hover:border-primary-hover hover:bg-primary-hover',
  secondary:
    'border-outline bg-surface text-on-bg hover:border-outline-strong hover:bg-surface-container-high',
  subtle:
    'border-outline/80 bg-surface-container text-on-bg hover:border-outline-strong hover:bg-surface-container-high',
  ghost:
    'border-transparent bg-transparent text-on-bg-secondary hover:bg-surface-container-high hover:text-on-bg',
  danger: 'border-status-down bg-status-down text-white hover:opacity-90',
};

const SIZE_CLASSES: Record<ButtonSize, string> = {
  xs: 'h-7 px-2 text-xs',
  sm: 'h-8 px-3 text-xs',
  md: 'h-9 px-3.5 text-sm',
};

/** Renders a standardized operational button with consistent hierarchy and focus handling. */
export function Button({
  variant = 'secondary',
  size = 'md',
  loading = false,
  leftIcon,
  rightIcon,
  disabled,
  className = '',
  type = 'button',
  children,
  ref,
  ...rest
}: ButtonProps) {
  return (
    <button
      ref={ref}
      type={type}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
      className={`${BASE_BUTTON_CLASS} ${VARIANT_CLASSES[variant]} ${SIZE_CLASSES[size]} ${className}`.trim()}
      {...rest}
    >
      {loading ? (
        <span
          aria-hidden="true"
          className="inline-block h-3.5 w-3.5 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
        />
      ) : (
        leftIcon
      )}
      {children}
      {!loading && rightIcon}
    </button>
  );
}

export interface IconButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: Exclude<ButtonVariant, 'primary'>;
  size?: 'sm' | 'md';
  active?: boolean;
  ref?: Ref<HTMLButtonElement>;
}

const ICON_SIZE_CLASSES: Record<'sm' | 'md', string> = {
  sm: 'h-8 w-8',
  md: 'h-9 w-9',
};

/** Renders a square icon-only button with consistent target size, hairline border, and focus ring. */
export function IconButton({
  variant = 'ghost',
  size = 'md',
  active = false,
  className = '',
  type = 'button',
  ref,
  ...rest
}: IconButtonProps) {
  const activeClass = active
    ? 'border-primary-border bg-primary-soft text-primary'
    : VARIANT_CLASSES[variant];

  return (
    <button
      ref={ref}
      type={type}
      className={`${BASE_BUTTON_CLASS} ${ICON_SIZE_CLASSES[size]} ${activeClass} ${className}`.trim()}
      {...rest}
    />
  );
}
