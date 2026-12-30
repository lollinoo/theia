/**
 * Renders auth gate UI behavior for the Theia frontend.
 * Keeps authentication form state inside a dedicated child component that unmounts once authenticated
 * so credentials, usernames, reset tokens, and banners never leak across sessions.
 */
import { type FormEvent, type ReactNode, useId, useRef, useState } from 'react';
import {
  type AuthSession,
  type ChangePasswordPayload,
  type LoginPayload,
  resetPasswordWithToken,
} from '../api/client';
import { useAuth } from '../contexts/AuthContext';
import { MaterialIcon } from './MaterialIcon';
import { InlineNotice, StatusGlyph } from './ui';

interface AuthGateProps {
  children: ReactNode;
}

function messageFromError(error: unknown, fallback: string): string {
  return error instanceof Error ? error.message : fallback;
}

type PasswordPolicyResult = {
  length: boolean;
  noOuterWhitespace: boolean;
  uppercase: boolean;
  lowercase: boolean;
  number: boolean;
  special: boolean;
  valid: boolean;
};

/** Evaluates password policy directly against the exact string submitted to the backend. */
function evaluatePasswordPolicy(password: string): PasswordPolicyResult {
  const characters = Array.from(password);
  const noOuterWhitespace = password === password.trim();

  const result = {
    length: characters.length >= 10 && characters.length <= 24,
    noOuterWhitespace,
    uppercase: /\p{Lu}/u.test(password),
    lowercase: /\p{Ll}/u.test(password),
    number: /\p{Nd}/u.test(password),
    special: /[\p{P}\p{S}]/u.test(password),
  };

  return {
    ...result,
    valid:
      result.length &&
      result.noOuterWhitespace &&
      result.uppercase &&
      result.lowercase &&
      result.number &&
      result.special,
  };
}

function PasswordRequirementItem({ met, children }: { met: boolean; children: ReactNode }) {
  return (
    <li className="flex items-center justify-between gap-3">
      <span>{children}</span>
      <span
        className={`inline-flex items-center gap-1 font-medium ${
          met ? 'text-status-up' : 'text-on-bg-muted'
        }`}
      >
        <StatusGlyph status={met ? 'ok' : 'unknown'} size={9} />
        {met ? 'Met' : 'Not met'}
      </span>
    </li>
  );
}

function AuthCardShell({
  title,
  subtitle,
  children,
  onSubmit,
}: {
  title: string;
  subtitle: string;
  children: ReactNode;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
}) {
  return (
    <div className="flex min-h-screen w-screen items-center justify-center bg-bg px-4 py-8 text-on-bg">
      <form
        className="w-full max-w-sm overflow-hidden rounded-xl border border-outline-strong bg-surface shadow-panel"
        onSubmit={onSubmit}
      >
        <div className="flex items-center gap-3 border-b border-rail-border bg-rail-bg px-5 py-4 text-rail-ink">
          <img
            src="/branding/theia-icon.png"
            alt=""
            width={28}
            height={28}
            className="h-7 w-7 shrink-0"
          />
          <div className="min-w-0">
            <h1 className="truncate text-base font-semibold tracking-tight text-rail-ink">
              {title}
            </h1>
            <p className="mt-0.5 text-xs text-rail-ink-muted">{subtitle}</p>
          </div>
        </div>
        <div className="p-5">{children}</div>
      </form>
    </div>
  );
}

function PasswordRequirementsList({
  policy,
  confirmationMatches,
  differentFromCurrent,
}: {
  policy: PasswordPolicyResult;
  confirmationMatches: boolean;
  differentFromCurrent?: boolean;
}) {
  return (
    <section className="mb-4 rounded-md border border-outline-subtle bg-bg/60 p-3 text-xs text-on-bg-secondary">
      <h2 className="mb-2 text-sm font-medium text-on-bg">Password requirements</h2>
      <ul className="space-y-1">
        <PasswordRequirementItem met={policy.length}>10 to 24 characters</PasswordRequirementItem>
        {!policy.noOuterWhitespace && (
          <PasswordRequirementItem met={false}>
            No leading or trailing spaces
          </PasswordRequirementItem>
        )}
        <PasswordRequirementItem met={policy.uppercase}>
          At least one uppercase letter
        </PasswordRequirementItem>
        <PasswordRequirementItem met={policy.lowercase}>
          At least one lowercase letter
        </PasswordRequirementItem>
        <PasswordRequirementItem met={policy.number}>At least one number</PasswordRequirementItem>
        <PasswordRequirementItem met={policy.special}>
          At least one special character
        </PasswordRequirementItem>
        <PasswordRequirementItem met={confirmationMatches}>Passwords match</PasswordRequirementItem>
        {differentFromCurrent !== undefined && (
          <PasswordRequirementItem met={differentFromCurrent}>
            Different from current password
          </PasswordRequirementItem>
        )}
      </ul>
    </section>
  );
}

function PasswordInput({
  label,
  revealLabel,
  autoComplete,
  value,
  onChange,
  className = 'mb-4',
}: {
  label: string;
  revealLabel: string;
  autoComplete: string;
  value: string;
  onChange: (value: string) => void;
  className?: string;
}) {
  const inputId = useId();
  const [visible, setVisible] = useState(false);
  const action = visible ? 'Hide' : 'Show';

  return (
    <div className={`${className} block`}>
      <label htmlFor={inputId} className="mb-1.5 block text-xs font-medium text-on-bg-secondary">
        {label}
      </label>
      <div className="flex rounded-md border border-outline bg-surface-container transition-colors focus-within:border-primary focus-within:ring-2 focus-within:ring-focus-ring">
        <input
          id={inputId}
          className="h-9 min-w-0 flex-1 rounded-l-md bg-transparent px-3 text-sm text-on-bg outline-none"
          autoComplete={autoComplete}
          type={visible ? 'text' : 'password'}
          value={value}
          onChange={(event) => onChange(event.target.value)}
        />
        <button
          aria-label={`${action} ${revealLabel}`}
          className="flex shrink-0 items-center rounded-r-md border-l border-outline px-2.5 text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
          type="button"
          onClick={() => setVisible((current) => !current)}
        >
          <MaterialIcon name={visible ? 'visibility_off' : 'visibility'} size={16} />
        </button>
      </div>
    </div>
  );
}

interface AuthFormsProps {
  mustChangePassword: boolean;
  sessionError: string | null;
  login: (payload: LoginPayload) => Promise<AuthSession>;
  changePassword: (payload: ChangePasswordPayload) => Promise<AuthSession>;
}

/** Owns all login, reset-token, and forced-password-change form state and unmounts once signed in. */
function AuthForms({ mustChangePassword, sessionError, login, changePassword }: AuthFormsProps) {
  const [mode, setMode] = useState<'login' | 'reset'>('login');
  const [identifier, setIdentifier] = useState('');
  const [password, setPassword] = useState('');
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [resetToken, setResetToken] = useState('');
  const [resetNewPassword, setResetNewPassword] = useState('');
  const [resetConfirmPassword, setResetConfirmPassword] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const submittingRef = useRef(false);

  const forcedPasswordPolicy = evaluatePasswordPolicy(newPassword);
  const forcedPasswordConfirmationMatches =
    newPassword !== '' && confirmPassword !== '' && newPassword === confirmPassword;
  const forcedPasswordDifferentFromCurrent =
    currentPassword !== '' && newPassword !== '' && currentPassword !== newPassword;
  const canSubmitForcedPasswordChange =
    !submitting &&
    currentPassword.trim() !== '' &&
    forcedPasswordPolicy.valid &&
    forcedPasswordConfirmationMatches &&
    forcedPasswordDifferentFromCurrent;
  const resetPasswordPolicy = evaluatePasswordPolicy(resetNewPassword);
  const resetPasswordConfirmationMatches =
    resetNewPassword !== '' &&
    resetConfirmPassword !== '' &&
    resetNewPassword === resetConfirmPassword;
  const canSubmitPasswordReset =
    !submitting &&
    resetToken.trim() !== '' &&
    resetPasswordPolicy.valid &&
    resetPasswordConfirmationMatches;

  async function handleLogin(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submitting || submittingRef.current) {
      return;
    }
    if (identifier.trim() === '' || password.trim() === '') {
      return;
    }

    submittingRef.current = true;
    setSubmitting(true);
    setError(null);
    setSuccess(null);
    try {
      const session = await login({ identifier: identifier.trim(), password });
      if (!session.authenticated) {
        setError('Invalid username or password');
        return;
      }
      setPassword('');
    } catch (loginError) {
      setError(messageFromError(loginError, 'Invalid username or password'));
    } finally {
      submittingRef.current = false;
      setSubmitting(false);
    }
  }

  async function handlePasswordChange(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submitting || submittingRef.current) {
      return;
    }
    setError(null);
    setSuccess(null);
    if (!canSubmitForcedPasswordChange) {
      return;
    }
    if (newPassword !== confirmPassword) {
      setError('New passwords do not match');
      return;
    }

    submittingRef.current = true;
    setSubmitting(true);
    try {
      await changePassword({
        current_password: currentPassword,
        new_password: newPassword,
      });
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
    } catch (changeError) {
      setError(messageFromError(changeError, 'Unable to change password'));
    } finally {
      submittingRef.current = false;
      setSubmitting(false);
    }
  }

  async function handlePasswordReset(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submitting || submittingRef.current) {
      return;
    }
    setError(null);
    setSuccess(null);
    if (!canSubmitPasswordReset) {
      return;
    }
    if (resetNewPassword !== resetConfirmPassword) {
      setError('New passwords do not match');
      return;
    }

    submittingRef.current = true;
    setSubmitting(true);
    try {
      await resetPasswordWithToken({
        token: resetToken.trim(),
        new_password: resetNewPassword,
      });
      setResetToken('');
      setResetNewPassword('');
      setResetConfirmPassword('');
      setMode('login');
      setSuccess('Password reset complete. Sign in with your new password.');
    } catch (resetError) {
      setError(messageFromError(resetError, 'Unable to reset password'));
    } finally {
      submittingRef.current = false;
      setSubmitting(false);
    }
  }

  if (mustChangePassword) {
    return (
      <AuthCardShell
        title="Password change required"
        subtitle="Set a new password to continue."
        onSubmit={handlePasswordChange}
      >
        <PasswordInput
          key="forced-current"
          label="Current password"
          revealLabel="current password"
          autoComplete="current-password"
          value={currentPassword}
          onChange={setCurrentPassword}
        />
        <PasswordInput
          key="forced-new"
          label="New password"
          revealLabel="new password"
          autoComplete="new-password"
          value={newPassword}
          onChange={setNewPassword}
        />
        <PasswordRequirementsList
          policy={forcedPasswordPolicy}
          confirmationMatches={forcedPasswordConfirmationMatches}
          differentFromCurrent={forcedPasswordDifferentFromCurrent}
        />
        <PasswordInput
          label="Confirm new password"
          revealLabel="confirm password"
          autoComplete="new-password"
          value={confirmPassword}
          onChange={setConfirmPassword}
          className="mb-5"
        />
        {error && (
          <InlineNotice tone="warning" className="mb-4">
            {error}
          </InlineNotice>
        )}
        <button
          className="theia-button-primary flex w-full"
          disabled={!canSubmitForcedPasswordChange}
          type="submit"
        >
          {submitting ? 'Changing password' : 'Change password'}
        </button>
      </AuthCardShell>
    );
  }

  if (mode === 'reset') {
    return (
      <AuthCardShell
        title="Reset password"
        subtitle="Enter your one-time reset token."
        onSubmit={handlePasswordReset}
      >
        <label className="mb-4 block">
          <span className="mb-1.5 block text-xs font-medium text-on-bg-secondary">
            One-time reset token
          </span>
          <input
            className="theia-input font-mono theia-tabular"
            autoComplete="one-time-code"
            value={resetToken}
            onChange={(event) => setResetToken(event.target.value)}
          />
        </label>
        <PasswordInput
          key="reset-new"
          label="New password"
          revealLabel="new password"
          autoComplete="new-password"
          value={resetNewPassword}
          onChange={setResetNewPassword}
        />
        <PasswordRequirementsList
          policy={resetPasswordPolicy}
          confirmationMatches={resetPasswordConfirmationMatches}
        />
        <PasswordInput
          label="Confirm new password"
          revealLabel="confirm password"
          autoComplete="new-password"
          value={resetConfirmPassword}
          onChange={setResetConfirmPassword}
          className="mb-5"
        />
        {error && (
          <InlineNotice tone="warning" className="mb-4">
            {error}
          </InlineNotice>
        )}
        <button
          className="theia-button-primary flex w-full"
          disabled={!canSubmitPasswordReset}
          type="submit"
        >
          {submitting ? 'Resetting password' : 'Reset password'}
        </button>
        <button
          className="theia-button-secondary mt-2.5 flex w-full"
          type="button"
          onClick={() => {
            setMode('login');
            setResetToken('');
            setResetNewPassword('');
            setResetConfirmPassword('');
            setError(null);
          }}
        >
          Back to sign in
        </button>
      </AuthCardShell>
    );
  }

  return (
    <AuthCardShell title="Theia" subtitle="Sign in to Theia" onSubmit={handleLogin}>
      <label className="mb-4 block">
        <span className="mb-1.5 block text-xs font-medium text-on-bg-secondary">
          Username or email
        </span>
        <input
          className="theia-input"
          autoComplete="username"
          value={identifier}
          onChange={(event) => setIdentifier(event.target.value)}
        />
      </label>
      <PasswordInput
        key="login-password"
        label="Password"
        revealLabel="password"
        autoComplete="current-password"
        value={password}
        onChange={setPassword}
        className="mb-5"
      />
      {(error || sessionError) && (
        <InlineNotice tone="warning" className="mb-4">
          {error ?? sessionError}
        </InlineNotice>
      )}
      {success && (
        <InlineNotice tone="ok" className="mb-4">
          {success}
        </InlineNotice>
      )}
      <button
        className="theia-button-primary flex w-full"
        disabled={submitting || identifier.trim() === '' || password.trim() === ''}
        type="submit"
      >
        {submitting ? 'Signing in' : 'Sign in'}
      </button>
      <button
        className="theia-button-secondary mt-2.5 w-full"
        type="button"
        onClick={() => {
          setMode('reset');
          setPassword('');
          setError(null);
          setSuccess(null);
        }}
      >
        Use reset token
      </button>
    </AuthCardShell>
  );
}

/** Renders the AuthGate component within the UI component boundary. */
export function AuthGate({ children }: AuthGateProps) {
  const { status, user, error: sessionError, login, changePassword } = useAuth();

  if (status === 'authenticated' && user && !user.must_change_password) {
    return <>{children}</>;
  }

  if (status === 'checking') {
    return (
      <div className="flex h-screen w-screen items-center justify-center bg-bg text-on-bg">
        <div className="text-sm text-on-bg-secondary">Loading</div>
      </div>
    );
  }

  const mustChangePassword = status === 'authenticated' && user?.must_change_password === true;
  const formKey = mustChangePassword ? `force-change:${user.id}` : 'guest';

  return (
    <AuthForms
      key={formKey}
      mustChangePassword={mustChangePassword}
      sessionError={sessionError}
      login={login}
      changePassword={changePassword}
    />
  );
}
