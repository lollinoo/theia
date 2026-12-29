/**
 * Exercises auth gate component behavior so refactors preserve the documented contract.
 */
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  type AuthUser,
  changePassword,
  fetchCurrentUser,
  loginUser,
  logoutUser,
  resetPasswordWithToken,
} from '../api/client';
import { AuthProvider, useAuth } from '../contexts/AuthContext';
import { AuthGate } from './AuthGate';

vi.mock('../api/client', () => ({
  fetchCurrentUser: vi.fn(),
  loginUser: vi.fn(),
  logoutUser: vi.fn(),
  changePassword: vi.fn(),
  resetPasswordWithToken: vi.fn(),
}));

function renderGate() {
  return render(
    <AuthProvider>
      <AuthGate>
        <div>secured app</div>
      </AuthGate>
    </AuthProvider>,
  );
}

function authUser(overrides: Partial<AuthUser> = {}): AuthUser {
  return {
    id: 'user-1',
    username: 'alice',
    email: 'alice@example.test',
    display_name: 'Alice',
    status: 'active',
    must_change_password: false,
    roles: ['operator'],
    permissions: [],
    ...overrides,
  };
}

async function renderForcedPasswordChange() {
  vi.mocked(fetchCurrentUser).mockResolvedValue({
    authenticated: true,
    user: authUser({ must_change_password: true }),
  });

  renderGate();

  expect(await screen.findByText('Password change required')).toBeInTheDocument();
}

describe('AuthGate', () => {
  beforeEach(() => {
    vi.mocked(fetchCurrentUser).mockReset();
    vi.mocked(loginUser).mockReset();
    vi.mocked(logoutUser).mockReset();
    vi.mocked(changePassword).mockReset();
    vi.mocked(resetPasswordWithToken).mockReset();
  });

  it('renders children when a password session already exists', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({
      authenticated: true,
      user: authUser(),
    });

    renderGate();

    expect(await screen.findByText('secured app')).toBeInTheDocument();
  });

  it('logs in with identifier and password before rendering children', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({ authenticated: false });
    vi.mocked(loginUser).mockResolvedValue({
      authenticated: true,
      user: authUser({ username: 'administrator' }),
    });

    renderGate();

    fireEvent.change(await screen.findByLabelText('Username or email'), {
      target: { value: 'administrator' },
    });
    fireEvent.change(screen.getByLabelText('Password'), {
      target: { value: 'theia' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));

    await waitFor(() => {
      expect(loginUser).toHaveBeenCalledWith({
        identifier: 'administrator',
        password: 'theia',
      });
    });
    expect(await screen.findByText('secured app')).toBeInTheDocument();
  });

  it('does not prefill the sign-in identifier', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({ authenticated: false });

    renderGate();

    expect(await screen.findByLabelText('Username or email')).toHaveValue('');
  });

  it('blocks the app until a required password change completes', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({
      authenticated: true,
      user: authUser({ must_change_password: true }),
    });
    vi.mocked(changePassword).mockResolvedValue({
      authenticated: true,
      user: authUser({ must_change_password: false }),
    });

    renderGate();

    expect(await screen.findByText('Password change required')).toBeInTheDocument();
    expect(screen.queryByText('secured app')).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Current password'), {
      target: { value: 'old-password' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Change password' }));

    await waitFor(() => {
      expect(changePassword).toHaveBeenCalledWith({
        current_password: 'old-password',
        new_password: 'NewPass123!',
      });
    });
    expect(await screen.findByText('secured app')).toBeInTheDocument();
  });

  it('shows password requirements during a required password change', async () => {
    await renderForcedPasswordChange();

    expect(screen.getByText('Password requirements')).toBeInTheDocument();
    expect(screen.getByText('10 to 24 characters')).toBeInTheDocument();
    expect(screen.getByText('At least one uppercase letter')).toBeInTheDocument();
    expect(screen.getByText('At least one lowercase letter')).toBeInTheDocument();
    expect(screen.getByText('At least one number')).toBeInTheDocument();
    expect(screen.getByText('At least one special character')).toBeInTheDocument();
    expect(screen.getByText('Passwords match')).toBeInTheDocument();
  });

  it('keeps password change disabled for invalid new passwords', async () => {
    await renderForcedPasswordChange();

    fireEvent.change(screen.getByLabelText('Current password'), {
      target: { value: 'old-password' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'short' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'short' },
    });

    expect(screen.getByRole('button', { name: 'Change password' })).toBeDisabled();
    expect(changePassword).not.toHaveBeenCalled();
  });

  it('enables password change for a valid new password and matching confirmation', async () => {
    await renderForcedPasswordChange();

    fireEvent.change(screen.getByLabelText('Current password'), {
      target: { value: 'old-password' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'NewPass123!' },
    });

    expect(screen.getByRole('button', { name: 'Change password' })).not.toBeDisabled();
  });

  it('keeps password change disabled when confirmation does not match', async () => {
    await renderForcedPasswordChange();

    fireEvent.change(screen.getByLabelText('Current password'), {
      target: { value: 'old-password' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'OtherPass1!' },
    });

    expect(screen.getByRole('button', { name: 'Change password' })).toBeDisabled();
    expect(screen.getByText('Passwords match').closest('li')).toHaveTextContent('Not met');
  });

  it('keeps password change disabled when the new password equals the current password', async () => {
    await renderForcedPasswordChange();

    fireEvent.change(screen.getByLabelText('Current password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'NewPass123!' },
    });

    expect(screen.getByRole('button', { name: 'Change password' })).toBeDisabled();
    expect(screen.getByText('Different from current password').closest('li')).toHaveTextContent(
      'Not met',
    );
  });

  it('keeps password change disabled when composition requirements are not met', async () => {
    await renderForcedPasswordChange();

    fireEvent.change(screen.getByLabelText('Current password'), {
      target: { value: 'old-password' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'nouppercase1!' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'nouppercase1!' },
    });

    expect(screen.getByRole('button', { name: 'Change password' })).toBeDisabled();
    expect(screen.getByText('At least one uppercase letter').closest('li')).toHaveTextContent(
      'Not met',
    );
  });

  it('shows password reveal controls on the required password change form even when empty', async () => {
    await renderForcedPasswordChange();

    const currentPasswordInput = screen.getByLabelText('Current password');
    expect(screen.getByRole('button', { name: 'Show current password' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Show new password' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Show confirm password' })).toBeInTheDocument();
    expect(currentPasswordInput).toHaveAttribute('type', 'password');

    fireEvent.click(screen.getByRole('button', { name: 'Show current password' }));

    expect(currentPasswordInput).toHaveAttribute('type', 'text');
    expect(screen.getByRole('button', { name: 'Hide current password' })).toBeInTheDocument();
  });

  it('keeps the app behind the login form when the session probe fails', async () => {
    vi.mocked(fetchCurrentUser).mockRejectedValue(new Error('network unavailable'));

    renderGate();

    expect(await screen.findByText('Sign in to Theia')).toBeInTheDocument();
    expect(screen.queryByText('secured app')).not.toBeInTheDocument();
  });

  it('completes a one-time reset token before returning to sign in', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({ authenticated: false });
    vi.mocked(resetPasswordWithToken).mockResolvedValue(undefined);

    renderGate();

    fireEvent.click(await screen.findByRole('button', { name: 'Use reset token' }));
    fireEvent.change(screen.getByLabelText('One-time reset token'), {
      target: { value: ' reset-token-1 ' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Reset password' }));

    await waitFor(() => {
      expect(resetPasswordWithToken).toHaveBeenCalledWith({
        token: 'reset-token-1',
        new_password: 'NewPass123!',
      });
    });
    expect(loginUser).not.toHaveBeenCalled();
    expect(
      await screen.findByText('Password reset complete. Sign in with your new password.'),
    ).toBeInTheDocument();
  });

  it('shows live password requirements on the reset token form', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({ authenticated: false });

    renderGate();

    fireEvent.click(await screen.findByRole('button', { name: 'Use reset token' }));

    expect(screen.getByText('Password requirements')).toBeInTheDocument();
    expect(screen.getByText('10 to 24 characters')).toBeInTheDocument();
    expect(screen.getByText('At least one uppercase letter')).toBeInTheDocument();
    expect(screen.getByText('At least one lowercase letter')).toBeInTheDocument();
    expect(screen.getByText('At least one number')).toBeInTheDocument();
    expect(screen.getByText('At least one special character')).toBeInTheDocument();
    expect(screen.getByText('Passwords match')).toBeInTheDocument();
  });

  it('keeps reset token submission disabled until new password requirements pass', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({ authenticated: false });

    renderGate();

    fireEvent.click(await screen.findByRole('button', { name: 'Use reset token' }));
    fireEvent.change(screen.getByLabelText('One-time reset token'), {
      target: { value: 'reset-token-1' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'short' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'short' },
    });

    expect(screen.getByRole('button', { name: 'Reset password' })).toBeDisabled();
    expect(resetPasswordWithToken).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'NewPass123!' },
    });

    expect(screen.getByRole('button', { name: 'Reset password' })).not.toBeDisabled();
  });

  it('clears login identifier and alerts after logging in and later logging out', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({ authenticated: false });
    vi.mocked(resetPasswordWithToken).mockResolvedValue(undefined);
    vi.mocked(loginUser).mockResolvedValue({
      authenticated: true,
      user: authUser({ username: 'alice' }),
    });
    vi.mocked(logoutUser).mockResolvedValue({ authenticated: false });

    function SecuredContent() {
      const { logout } = useAuth();
      return (
        <div>
          <span>secured app</span>
          <button
            type="button"
            onClick={() => {
              void logout();
            }}
          >
            Sign out
          </button>
        </div>
      );
    }

    render(
      <AuthProvider>
        <AuthGate>
          <SecuredContent />
        </AuthGate>
      </AuthProvider>,
    );

    // Trigger a success banner via password reset first, then log in as Alice.
    fireEvent.click(await screen.findByRole('button', { name: 'Use reset token' }));
    fireEvent.change(screen.getByLabelText('One-time reset token'), {
      target: { value: 'reset-token-1' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Reset password' }));
    expect(
      await screen.findByText('Password reset complete. Sign in with your new password.'),
    ).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Username or email'), {
      target: { value: 'alice@example.test' },
    });
    fireEvent.change(screen.getByLabelText('Password'), {
      target: { value: 'NewPass123!' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByText('secured app')).toBeInTheDocument();

    // Logging out remounts a clean AuthForms instance with empty fields and no stale alerts.
    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }));

    expect(await screen.findByLabelText('Username or email')).toHaveValue('');
    expect(screen.getByLabelText('Password')).toHaveValue('');
    expect(
      screen.queryByText('Password reset complete. Sign in with your new password.'),
    ).not.toBeInTheDocument();
  });

  it('validates the exact submitted password string and rejects space-padded overlong passwords', async () => {
    await renderForcedPasswordChange();

    const padded25CharPassword = 'Aa1!56789012345678901234 ';
    expect(padded25CharPassword.length).toBe(25);

    fireEvent.change(screen.getByLabelText('Current password'), {
      target: { value: 'old-password' },
    });
    fireEvent.change(screen.getByLabelText('New password'), {
      target: { value: padded25CharPassword },
    });
    fireEvent.change(screen.getByLabelText('Confirm new password'), {
      target: { value: padded25CharPassword },
    });

    expect(screen.getByRole('button', { name: 'Change password' })).toBeDisabled();
    expect(screen.getByText('10 to 24 characters').closest('li')).toHaveTextContent('Not met');
    expect(screen.getByText('No leading or trailing spaces').closest('li')).toHaveTextContent(
      'Not met',
    );
  });

  it('prevents duplicate login requests while a sign-in request is already in flight', async () => {
    let resolveLogin!: (value: Awaited<ReturnType<typeof loginUser>>) => void;
    vi.mocked(fetchCurrentUser).mockResolvedValue({ authenticated: false });
    vi.mocked(loginUser).mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveLogin = resolve;
        }),
    );

    renderGate();

    const identifierInput = await screen.findByLabelText('Username or email');
    const form = identifierInput.closest('form')!;
    fireEvent.change(identifierInput, { target: { value: 'administrator' } });
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'theia' } });

    fireEvent.submit(form);
    fireEvent.submit(form);

    expect(loginUser).toHaveBeenCalledTimes(1);

    resolveLogin({ authenticated: true, user: authUser() });
    expect(await screen.findByText('secured app')).toBeInTheDocument();
  });
});
