/**
 * Exercises user settings page settings behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  changePassword,
  fetchBridgeConnectorConfig,
  fetchUserSettings,
  generateBridgeSecret,
  revokeBridgeSecret,
  rotateBridgeSecret,
  type UserSettingsResponse,
  updateUserSettings,
} from '../../api/client';
import { UserSettingsPage } from './UserSettingsPage';

const authRefreshMock = vi.fn();

vi.mock('../../contexts/AuthContext', () => ({
  useAuth: () => ({
    status: 'authenticated',
    user: null,
    error: null,
    refresh: authRefreshMock,
    login: vi.fn(),
    logout: vi.fn(),
    changePassword: vi.fn(),
    hasPermission: () => true,
  }),
}));

vi.mock('../../api/client', () => ({
  changePassword: vi.fn(),
  fetchBridgeConnectorConfig: vi.fn(),
  fetchUserSettings: vi.fn(),
  generateBridgeSecret: vi.fn(),
  revokeBridgeSecret: vi.fn(),
  rotateBridgeSecret: vi.fn(),
  updateUserSettings: vi.fn(),
}));

const activeSettings: UserSettingsResponse = {
  user: {
    id: 'user-1',
    username: 'alice',
    email: 'alice@example.test',
    display_name: 'Alice',
  },
  preferences: {
    timezone: 'UTC',
    locale: 'en-US',
    bridge_port: 1337,
    global_bridge_port: 1337,
    bridge_port_override: null,
  },
  bridge: {
    configured: true,
    credential: {
      id: 'cred-1',
      secret_prefix: 'theia_bridge_public',
      status: 'active',
      created_at: '2026-05-21T10:00:00Z',
    },
  },
};

function restoreOwnProperty(
  object: object,
  property: PropertyKey,
  descriptor?: PropertyDescriptor,
) {
  if (descriptor) {
    Object.defineProperty(object, property, descriptor);
    return;
  }
  Reflect.deleteProperty(object, property);
}

describe('UserSettingsPage', () => {
  let openSpy: ReturnType<typeof vi.spyOn>;
  let clipboardDescriptor: PropertyDescriptor | undefined;
  let execCommandDescriptor: PropertyDescriptor | undefined;

  beforeEach(() => {
    vi.clearAllMocks();
    clipboardDescriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    execCommandDescriptor = Object.getOwnPropertyDescriptor(document, 'execCommand');
    openSpy = vi.spyOn(window, 'open').mockImplementation(() => null);
    authRefreshMock.mockResolvedValue({ authenticated: true });
    vi.mocked(fetchUserSettings).mockResolvedValue(activeSettings);
    vi.mocked(updateUserSettings).mockResolvedValue(activeSettings);
    vi.mocked(changePassword).mockResolvedValue({ authenticated: true });
    vi.mocked(rotateBridgeSecret).mockResolvedValue({
      secret: 'theia_bridge_rotated_secret',
      credential: activeSettings.bridge.credential!,
      shown_once: true,
    });
    vi.mocked(revokeBridgeSecret).mockResolvedValue({
      ...activeSettings.bridge.credential!,
      status: 'revoked',
      revoked_at: '2026-05-22T10:00:00Z',
    });
    vi.mocked(fetchBridgeConnectorConfig).mockResolvedValue({
      config: {
        theia_base_url: 'http://localhost:3000',
        theia_origin: 'http://localhost:3000',
      },
      downloads: [
        {
          label: 'Linux x64',
          os: 'linux',
          arch: 'amd64',
          url: '/api/v1/settings/bridge/connector/download/linux/amd64',
          available: false,
        },
        {
          label: 'Windows x64',
          os: 'windows',
          arch: 'amd64',
          url: '/api/v1/settings/bridge/connector/download/windows/amd64',
          available: true,
        },
        {
          label: 'macOS Intel',
          os: 'darwin',
          arch: 'amd64',
          url: '/api/v1/settings/bridge/connector/download/darwin/amd64',
          available: false,
        },
      ],
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    openSpy.mockRestore();
    restoreOwnProperty(navigator, 'clipboard', clipboardDescriptor);
    restoreOwnProperty(document, 'execCommand', execCommandDescriptor);
  });

  it('renders unavailable connector binaries as disabled buttons and includes macOS targets', async () => {
    render(<UserSettingsPage />);

    await screen.findByRole('heading', { name: 'User Settings' });

    fireEvent.click(screen.getByRole('button', { name: 'Bridge connector actions' }));

    await waitFor(() => {
      expect(screen.getByRole('menuitem', { name: 'Download Linux x64' })).toBeDisabled();
    });
    expect(screen.getByRole('menuitem', { name: 'Download Windows x64' })).toHaveAttribute(
      'href',
      '/api/v1/settings/bridge/connector/download/windows/amd64',
    );
    expect(screen.getByRole('menuitem', { name: 'Download macOS Intel' })).toBeDisabled();
  });

  it('uses comboboxes for timezone and locale selections', async () => {
    render(<UserSettingsPage />);

    const timezone = await screen.findByRole('combobox', { name: 'Timezone' });
    const locale = screen.getByRole('combobox', { name: 'Locale' });

    expect(timezone).toHaveValue('UTC');
    expect(locale).toHaveValue('en-US');

    fireEvent.change(timezone, { target: { value: 'Europe/Rome' } });
    fireEvent.change(locale, { target: { value: 'it-IT' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save Profile' }));

    await waitFor(() => {
      expect(updateUserSettings).toHaveBeenCalledWith(
        expect.objectContaining({
          timezone: 'Europe/Rome',
          locale: 'it-IT',
        }),
      );
    });
    const payload = vi.mocked(updateUserSettings).mock.calls[0]?.[0] ?? {};
    expect(payload).not.toHaveProperty('bridge_port');
    expect(payload).not.toHaveProperty('bridge_port_override');
  });

  it('moves bridge port editing into the bridge connector section as an optional user override', async () => {
    render(<UserSettingsPage />);

    await screen.findByRole('heading', { name: 'User Settings' });

    const accountProfile = screen.getByRole('region', { name: 'Account Profile' });
    const bridgeConnector = screen.getByRole('region', { name: 'Bridge Connector' });

    expect(within(accountProfile).queryByRole('spinbutton', { name: 'Bridge port' })).toBeNull();
    expect(within(bridgeConnector).getByRole('spinbutton', { name: 'Bridge port' })).toHaveValue(
      1337,
    );
    expect(within(bridgeConnector).getByLabelText('Use global bridge port')).toBeChecked();
    expect(within(bridgeConnector).getByRole('spinbutton', { name: 'Bridge port' })).toBeDisabled();

    fireEvent.click(within(bridgeConnector).getByLabelText('Use global bridge port'));
    fireEvent.change(within(bridgeConnector).getByRole('spinbutton', { name: 'Bridge port' }), {
      target: { value: '1444' },
    });
    fireEvent.click(within(bridgeConnector).getByRole('button', { name: 'Save Bridge Port' }));

    await waitFor(() => {
      expect(updateUserSettings).toHaveBeenCalledWith({ bridge_port_override: 1444 });
    });
  });

  it('clears the user bridge port override when the global bridge port is selected', async () => {
    vi.mocked(fetchUserSettings).mockResolvedValue({
      ...activeSettings,
      preferences: {
        ...activeSettings.preferences,
        bridge_port: 1444,
        global_bridge_port: 1337,
        bridge_port_override: 1444,
      },
    });

    render(<UserSettingsPage />);

    await screen.findByRole('heading', { name: 'User Settings' });

    const bridgeConnector = screen.getByRole('region', { name: 'Bridge Connector' });
    expect(within(bridgeConnector).getByLabelText('Use global bridge port')).not.toBeChecked();

    fireEvent.click(within(bridgeConnector).getByLabelText('Use global bridge port'));
    fireEvent.click(within(bridgeConnector).getByRole('button', { name: 'Save Bridge Port' }));

    await waitFor(() => {
      expect(updateUserSettings).toHaveBeenCalledWith({ bridge_port_override: null });
    });
  });

  it('groups bridge connector secret and download actions in a menu', async () => {
    render(<UserSettingsPage />);

    await screen.findByRole('heading', { name: 'User Settings' });

    expect(screen.queryByRole('button', { name: 'Rotate Secret' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Revoke Secret' })).toBeNull();

    const menuButton = screen.getByRole('button', { name: 'Bridge connector actions' });
    expect(menuButton).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(menuButton);

    expect(menuButton).toHaveAttribute('aria-expanded', 'true');
    const menu = screen.getByRole('menu', { name: 'Bridge connector actions' });
    expect(within(menu).getByRole('menuitem', { name: 'Rotate Secret' })).toBeInTheDocument();
    expect(within(menu).getByRole('menuitem', { name: 'Revoke Secret' })).toBeInTheDocument();
    expect(within(menu).getByRole('menuitem', { name: 'Download Windows x64' })).toHaveAttribute(
      'href',
      '/api/v1/settings/bridge/connector/download/windows/amd64',
    );
  });

  it('falls back to textarea copy for the one-time bridge secret when clipboard is unavailable', async () => {
    const execCommand = vi.fn().mockReturnValue(true);
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      value: execCommand,
    });
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: undefined,
    });
    vi.mocked(fetchUserSettings).mockResolvedValue({
      ...activeSettings,
      bridge: {
        configured: false,
        credential: null,
      },
    });
    vi.mocked(generateBridgeSecret).mockResolvedValue({ secret: 'theia_bridge_secret_once' });

    render(<UserSettingsPage />);

    await screen.findByRole('heading', { name: 'User Settings' });

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Generate Bridge Secret' }));
    });
    await screen.findByText('theia_bridge_secret_once');

    vi.useFakeTimers();
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy Bridge Secret' }));
    });
    await act(async () => {});

    expect(execCommand).toHaveBeenCalledWith('copy');
    expect(screen.getByText('Bridge Secret copied')).toBeInTheDocument();
    const copiedButton = screen.getByRole('button', { name: 'Bridge Secret copied' });
    expect(within(copiedButton).getByText('check')).toBeInTheDocument();
    expect(copiedButton).toHaveClass('scale-105');

    act(() => {
      vi.advanceTimersByTime(1500);
    });

    const resetButton = screen.getByRole('button', { name: 'Copy Bridge Secret' });
    expect(within(resetButton).getByText('content_copy')).toBeInTheDocument();
    expect(resetButton).not.toHaveClass('scale-105');
  });

  it('opens the local connector setup wizard on the default bridge port', async () => {
    render(<UserSettingsPage />);

    await screen.findByRole('heading', { name: 'User Settings' });

    fireEvent.click(screen.getByRole('button', { name: 'Configure Local Connector' }));

    expect(openSpy).toHaveBeenCalledWith(
      'http://localhost:1337/setup',
      '_blank',
      'noopener,noreferrer',
    );
  });

  it('opens the local connector setup wizard on the effective bridge port', async () => {
    vi.mocked(fetchUserSettings).mockResolvedValue({
      ...activeSettings,
      preferences: {
        ...activeSettings.preferences,
        bridge_port: 9000,
        global_bridge_port: 1337,
        bridge_port_override: 9000,
      },
    });

    render(<UserSettingsPage />);

    await screen.findByRole('heading', { name: 'User Settings' });

    fireEvent.click(screen.getByRole('button', { name: 'Configure Local Connector' }));

    expect(openSpy).toHaveBeenCalledWith(
      'http://localhost:9000/setup',
      '_blank',
      'noopener,noreferrer',
    );
  });

  it('requires confirmation dialog before rotating or revoking the bridge secret and clears config snippet', async () => {
    render(<UserSettingsPage />);

    await screen.findByRole('heading', { name: 'User Settings' });

    // Load config snippet first to verify it is cleared after secret mutation.
    fireEvent.click(screen.getByRole('button', { name: 'Show Config' }));
    await screen.findByText(/theia_base_url/);

    // Rotate Secret -> must open ConfirmDialog, not call API yet.
    fireEvent.click(screen.getByRole('button', { name: 'Bridge connector actions' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Rotate Secret' }));

    expect(rotateBridgeSecret).not.toHaveBeenCalled();
    const rotateDialog = screen.getByRole('dialog', { name: 'Rotate Bridge Secret' });
    expect(rotateDialog).toHaveTextContent(/invalidates your active WinBox Bridge Connector/i);

    fireEvent.click(within(rotateDialog).getByRole('button', { name: 'Cancel' }));
    expect(rotateBridgeSecret).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    // Open again and confirm Rotate Secret.
    fireEvent.click(screen.getByRole('button', { name: 'Bridge connector actions' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Rotate Secret' }));
    const confirmedRotateDialog = screen.getByRole('dialog', { name: 'Rotate Bridge Secret' });
    fireEvent.click(within(confirmedRotateDialog).getByRole('button', { name: 'Rotate Secret' }));

    await waitFor(() => expect(rotateBridgeSecret).toHaveBeenCalledOnce());
    expect(await screen.findByText('theia_bridge_rotated_secret')).toBeInTheDocument();
    expect(screen.queryByText(/theia_base_url/)).not.toBeInTheDocument();

    // Dismiss button removes the one-time secret from DOM.
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss Bridge Secret' }));
    expect(screen.queryByText('theia_bridge_rotated_secret')).not.toBeInTheDocument();

    // Revoke Secret -> must open ConfirmDialog, not call API until confirmed.
    fireEvent.click(screen.getByRole('button', { name: 'Bridge connector actions' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Revoke Secret' }));
    expect(revokeBridgeSecret).not.toHaveBeenCalled();
    const revokeDialog = screen.getByRole('dialog', { name: 'Revoke Bridge Secret' });
    fireEvent.click(within(revokeDialog).getByRole('button', { name: 'Revoke Secret' }));

    await waitFor(() => expect(revokeBridgeSecret).toHaveBeenCalledOnce());
  });

  it('shows a retry gate when initial fetchUserSettings fails instead of rendering a blank editable form', async () => {
    vi.mocked(fetchUserSettings)
      .mockRejectedValueOnce(new Error('Profile service offline'))
      .mockResolvedValueOnce(activeSettings);

    render(<UserSettingsPage />);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Profile service offline');
    expect(screen.queryByRole('button', { name: 'Save Profile' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

    expect(await screen.findByRole('heading', { name: 'User Settings' })).toBeInTheDocument();
    expect(screen.getByLabelText('Display name')).toHaveValue('Alice');
  });

  it('syncs controlled profile fields, refreshes auth after saveProfile, validates passwords, and reloads after password change', async () => {
    const normalizedSettings: UserSettingsResponse = {
      ...activeSettings,
      user: {
        ...activeSettings.user,
        display_name: 'Alice Normalized',
      },
    };
    vi.mocked(updateUserSettings).mockResolvedValueOnce(normalizedSettings);

    render(<UserSettingsPage />);
    await screen.findByRole('heading', { name: 'User Settings' });

    const displayNameInput = screen.getByLabelText('Display name');
    fireEvent.change(displayNameInput, { target: { value: '  Alice  ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save Profile' }));

    await waitFor(() => expect(authRefreshMock).toHaveBeenCalledOnce());
    expect(displayNameInput).toHaveValue('Alice Normalized');

    // Password inputs have proper labels & autoComplete and block blank submits client-side.
    const currentPwd = screen.getByLabelText('Current password');
    const newPwd = screen.getByLabelText('New password');
    expect(currentPwd).toHaveAttribute('autocomplete', 'current-password');
    expect(newPwd).toHaveAttribute('autocomplete', 'new-password');

    fireEvent.click(screen.getByRole('button', { name: 'Change Password' }));
    expect(changePassword).not.toHaveBeenCalled();
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Current password and new password are required',
    );

    const fetchCallsBeforePwd = vi.mocked(fetchUserSettings).mock.calls.length;
    fireEvent.change(currentPwd, { target: { value: 'old-secret' } });
    fireEvent.change(newPwd, { target: { value: 'new-secret-123' } });
    fireEvent.click(screen.getByRole('button', { name: 'Change Password' }));

    await waitFor(() =>
      expect(changePassword).toHaveBeenCalledWith({
        current_password: 'old-secret',
        new_password: 'new-secret-123',
      }),
    );
    await waitFor(() =>
      expect(vi.mocked(fetchUserSettings).mock.calls.length).toBeGreaterThan(fetchCallsBeforePwd),
    );
  });
});
