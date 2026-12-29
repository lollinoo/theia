/**
 * Exercises dashboard component behavior so refactors preserve the documented contract.
 */
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Device } from '../types/api';
import { Dashboard } from './Dashboard';
import type { RuntimeDeviceRow } from './dashboard/runtimeDeviceRows';

const apiMocks = vi.hoisted(() => ({
  deleteDevice: vi.fn(),
  fetchDeviceCredentialProfiles: vi.fn(),
  fetchOrphanDevices: vi.fn(),
}));

vi.mock('../api/client', () => ({
  deleteDevice: (...args: unknown[]) => apiMocks.deleteDevice(...args),
  fetchDeviceCredentialProfiles: (...args: unknown[]) =>
    apiMocks.fetchDeviceCredentialProfiles(...args),
  fetchOrphanDevices: (...args: unknown[]) => apiMocks.fetchOrphanDevices(...args),
}));

// Mock sub-components that have their own complex dependencies
vi.mock('./dashboard/DeviceTable', () => ({
  DeviceTable: ({
    rows,
    onSSHCredentials,
    onDeletePermanently,
  }: {
    rows: RuntimeDeviceRow[];
    onSSHCredentials?: (device: Device) => void;
    onDeletePermanently?: (device: Device) => void;
  }) => (
    <table data-testid="device-table">
      <tbody>
        {rows.map((row) => (
          <tr key={row.id}>
            <td>{row.hostname}</td>
            <td>{row.ip}</td>
            <td>{row.statusState.label}</td>
            {onSSHCredentials && (
              <td>
                <button
                  type="button"
                  aria-label={`SSH credentials ${row.hostname}`}
                  onClick={() => onSSHCredentials(row.device)}
                >
                  SSH credentials
                </button>
              </td>
            )}
            {onDeletePermanently && (
              <td>
                <button
                  type="button"
                  aria-label={`Delete permanently ${row.hostname}`}
                  onClick={() => onDeletePermanently(row.device)}
                >
                  Delete permanently
                </button>
              </td>
            )}
          </tr>
        ))}
      </tbody>
    </table>
  ),
}));

vi.mock('./dashboard/FilterSelect', () => ({
  FilterSelect: ({
    label,
    value,
    onChange,
    options,
  }: {
    label: string;
    value: string;
    onChange: (v: string) => void;
    options: Array<{ value: string; label: string }>;
  }) => (
    <div data-testid={`filter-select-${label.toLowerCase()}`} data-value={value}>
      <button type="button">
        {label}: {value}
      </button>
      {options.map((option) => (
        <button
          key={`${label}-${option.value}`}
          type="button"
          onClick={() => onChange(option.value)}
        >
          {label} option {option.label}
        </button>
      ))}
    </div>
  ),
}));

vi.mock('./MaterialIcon', () => ({
  MaterialIcon: ({ name }: { name: string }) => (
    <span data-testid={`material-icon-${name}`}>{name}</span>
  ),
}));

vi.mock('../contexts/ThemeContext', () => ({
  useTheme: () => ({ resolvedTheme: 'dark' as const }),
  adaptAreaColor: (hex: string) => hex,
}));

vi.mock('./dashboard/SSHCredentialForm', () => ({
  SSHCredentialForm: ({
    deviceId,
    currentProfileId,
    onProfileChanged,
  }: {
    deviceId?: string;
    currentProfileId?: string;
    onProfileChanged?: (profileId: string | undefined) => void;
  }) => (
    <div
      data-testid="ssh-form"
      data-device-id={deviceId ?? ''}
      data-current-profile-id={currentProfileId ?? ''}
    >
      <button type="button" onClick={() => onProfileChanged?.('profile-saved')}>
        Save mocked SSH profile
      </button>
    </div>
  ),
}));

vi.mock('./dashboard/BackupPanel', () => ({
  BackupPanel: () => <div data-testid="backup-panel" />,
}));

vi.mock('./dashboard/BackupHistoryTable', () => ({
  BackupHistoryTable: () => <div data-testid="backup-history" />,
}));

vi.mock('./dashboard/BulkBackupPanel', () => ({
  BulkBackupPanel: ({ devices }: { devices: Device[] }) => (
    <div data-testid="bulk-backup" data-device-ids={devices.map((device) => device.id).join(',')} />
  ),
}));

vi.mock('./dashboard/ConfigViewer', () => ({
  ConfigViewer: () => <div data-testid="config-viewer" />,
}));

vi.mock('./dashboard/VendorSettingsPanel', () => ({
  VendorSettingsPanel: () => <div data-testid="vendor-settings" />,
}));

vi.mock('./SidePanel', () => ({
  SidePanel: ({ children, open }: { children: React.ReactNode; open: boolean }) =>
    open ? <div data-testid="side-panel">{children}</div> : null,
}));

function mockDevice(overrides: Partial<Device> = {}): Device {
  return {
    id: 'dev-1',
    hostname: 'router-01',
    ip: '10.0.0.1',
    device_type: 'router',
    status: 'up',
    sys_name: 'router-01',
    sys_descr: 'RouterOS',
    hardware_model: 'RB4011',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    backup_supported: true,
    metrics_source: 'prometheus',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1:9100',
    area_ids: [],
    ...overrides,
  };
}

describe('Dashboard', () => {
  beforeEach(() => {
    apiMocks.deleteDevice.mockReset();
    apiMocks.deleteDevice.mockResolvedValue(undefined);
    apiMocks.fetchDeviceCredentialProfiles.mockReset();
    apiMocks.fetchDeviceCredentialProfiles.mockResolvedValue([]);
    apiMocks.fetchOrphanDevices.mockReset();
    apiMocks.fetchOrphanDevices.mockResolvedValue([]);
  });

  it('renders device information when devices provided', () => {
    const devices = [
      mockDevice({ id: 'dev-1', hostname: 'router-01', ip: '10.0.0.1' }),
      mockDevice({ id: 'dev-2', hostname: 'switch-01', ip: '10.0.0.2', device_type: 'switch' }),
    ];

    render(<Dashboard devices={devices} areas={[]} snapshot={null} />);

    expect(screen.getByText('router-01')).toBeInTheDocument();
    expect(screen.getByText('10.0.0.1')).toBeInTheDocument();
    expect(screen.getByText('switch-01')).toBeInTheDocument();
    expect(screen.getByText('10.0.0.2')).toBeInTheDocument();
  });

  it('preserves incoming runtime-aware device status when snapshot status disagrees', () => {
    const devices = [mockDevice({ status: 'down' })];

    render(
      <Dashboard
        devices={devices}
        areas={[]}
        snapshot={{
          device_metrics: {},
          link_metrics: {},
          device_statuses: { 'dev-1': 'up' },
        }}
      />,
    );

    expect(screen.getByText('Down')).toBeInTheDocument();
  });

  it('shows loading state with skeleton table when loading is true and no devices exist', () => {
    const { container } = render(<Dashboard devices={[]} areas={[]} snapshot={null} loading />);

    // Skeleton table should show animate-pulse elements with reduced-motion guard
    const pulseElements = Array.from(container.querySelectorAll('.animate-pulse'));
    expect(pulseElements.length).toBeGreaterThan(0);
    for (const el of pulseElements) {
      expect(el.className).toContain('motion-reduce:animate-none');
    }
  });

  it('defaults loading to false and shows empty-map state when omitted on an empty map (F-36)', () => {
    const { container } = render(<Dashboard devices={[]} areas={[]} snapshot={null} />);

    expect(screen.getByText('No devices in this map')).toBeInTheDocument();
    expect(container.querySelectorAll('.animate-pulse')).toHaveLength(0);
  });

  it('shows an explicit empty-map state after a loaded map has no devices', () => {
    const { container } = render(
      <Dashboard devices={[]} areas={[]} snapshot={null} loading={false} />,
    );

    expect(screen.getByText('No devices in this map')).toBeInTheDocument();
    expect(container.querySelectorAll('.animate-pulse')).toHaveLength(0);
  });

  it('renders without crashing with minimal props', () => {
    const { container } = render(<Dashboard devices={[]} areas={[]} snapshot={null} />);
    expect(container.firstChild).toBeTruthy();
  });

  it('displays device count in font-mono badge', () => {
    const devices = [mockDevice()];
    const { container } = render(<Dashboard devices={devices} areas={[]} snapshot={null} />);

    // Device count badge with font-mono
    const badge = container.querySelector('.font-mono');
    expect(badge).toBeTruthy();
    expect(badge?.textContent).toContain('1 / 1');
  });

  it('renders FilterSelect controls (no native selects)', () => {
    render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);

    expect(screen.getByTestId('filter-select-status')).toBeInTheDocument();
    expect(screen.getByTestId('filter-select-type')).toBeInTheDocument();
    expect(screen.getByTestId('filter-select-area')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('Search devices...')).toBeInTheDocument();
    expect(screen.getByText('Backup All')).toBeInTheDocument();
    expect(screen.getByText('Open map')).toBeInTheDocument();
    expect(screen.getByText('Vendor Settings')).toBeInTheDocument();
  });

  it('loads unassigned devices and deletes one permanently after confirmation', async () => {
    const mapped = mockDevice({ id: 'mapped-1', hostname: 'mapped-router' });
    const orphan = mockDevice({
      id: 'orphan-1',
      hostname: 'orphan-01',
      ip: '10.0.0.32',
      status: 'unknown',
    });
    apiMocks.fetchOrphanDevices.mockResolvedValue([orphan]);

    render(<Dashboard devices={[mapped]} areas={[]} snapshot={null} />);

    fireEvent.click(screen.getByRole('button', { name: 'Show unassigned devices' }));

    expect(await screen.findByText('orphan-01')).toBeInTheDocument();
    expect(screen.queryByText('mapped-router')).toBeNull();
    expect(apiMocks.fetchOrphanDevices).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: 'Delete permanently orphan-01' }));

    expect(screen.getByRole('dialog', { name: 'Delete device permanently' })).toBeInTheDocument();
    expect(
      screen.getByText(/This permanently deletes orphan-01 from the global inventory/i),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Delete permanently' }));

    await waitFor(() => expect(apiMocks.deleteDevice).toHaveBeenCalledWith('orphan-1'));
    await waitFor(() => expect(screen.queryByText('orphan-01')).toBeNull());
  });

  it('uses unassigned devices for the bulk backup panel while scoped to unassigned', async () => {
    const mapped = mockDevice({ id: 'mapped-1', hostname: 'mapped-router' });
    const orphan = mockDevice({
      id: 'orphan-1',
      hostname: 'orphan-01',
      ip: '10.0.0.32',
      status: 'unknown',
    });
    apiMocks.fetchOrphanDevices.mockResolvedValue([orphan]);

    render(<Dashboard devices={[mapped]} areas={[]} snapshot={null} />);

    fireEvent.click(screen.getByRole('button', { name: 'Show unassigned devices' }));
    expect(await screen.findByText('orphan-01')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Backup All'));

    expect(screen.getByTestId('bulk-backup')).toHaveAttribute('data-device-ids', 'orphan-1');
  });

  it('calls onOpenMap from the Devices return-to-map action', () => {
    const onOpenMap = vi.fn();

    render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} onOpenMap={onOpenMap} />);

    const returnButton = screen.getByText('Open map').closest('button');
    expect(returnButton).not.toBeNull();
    fireEvent.click(returnButton as HTMLButtonElement);

    expect(onOpenMap).toHaveBeenCalledTimes(1);
  });

  it('renders DeviceTable when devices exist', () => {
    render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);

    expect(screen.getByTestId('device-table')).toBeInTheDocument();
  });

  it('shows the assigned SSH profile in the credentials panel even when it is WinBox-only', async () => {
    apiMocks.fetchDeviceCredentialProfiles.mockResolvedValue([
      { profile_id: 'profile-winbox', name: 'WinBox Admin', role: 'Admin', is_winbox: true },
    ]);

    render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);

    fireEvent.click(screen.getByRole('button', { name: 'SSH credentials router-01' }));

    expect(screen.getByTestId('ssh-form')).toHaveAttribute('data-current-profile-id', '');
    await waitFor(() =>
      expect(screen.getByTestId('ssh-form')).toHaveAttribute(
        'data-current-profile-id',
        'profile-winbox',
      ),
    );
  });

  it('filter bar does not render with border-b class (no-line rule)', () => {
    const { container } = render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);
    const filterBar = container.querySelector('.bg-surface\\/50');
    expect(filterBar).toBeTruthy();
    expect(filterBar?.className).not.toMatch(/border-b/);
  });

  it('gives the Devices search textbox priority space in the filter row', () => {
    const { container } = render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);

    const filterBar = container.querySelector('.bg-surface\\/50');
    const searchInput = screen.getByPlaceholderText('Search devices...');
    const searchField = screen.getByTestId('devices-search-field');

    expect(filterBar?.className).toContain('flex-wrap');
    expect(searchField).toContainElement(searchInput);
    expect(searchField.className).toContain('min-w-[min(26rem,100%)]');
    expect(searchField.className).toContain('flex-[2_1_24rem]');
  });

  it('adds enough top padding so the fixed navigation pill does not cover controls', () => {
    const { container } = render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);

    expect(container.firstElementChild?.className).toContain('pt-32');
    expect(container.firstElementChild?.className).toContain('sm:pt-[86px]');
    expect(container.firstElementChild?.className).not.toContain('pt-10');
    expect(container.firstElementChild?.className).not.toContain('pt-24');
  });

  it('shows no-filter-matches message when filters exclude all devices', () => {
    const devices = [mockDevice({ status: 'up' })];

    render(<Dashboard devices={devices} areas={[]} snapshot={null} />);

    // Type in search to filter out all devices
    const searchInput = screen.getByPlaceholderText('Search devices...');
    fireEvent.change(searchInput, { target: { value: 'nonexistent-device-xyz' } });

    expect(screen.getByText('No devices match your filters')).toBeInTheDocument();
    expect(screen.getByText('Clear filters')).toBeInTheDocument();
  });

  it('shows skeleton headers when loading and no devices are available yet', () => {
    const { container } = render(<Dashboard devices={[]} areas={[]} snapshot={null} loading />);
    expect(container.querySelector('thead')).toBeTruthy();
  });

  it('shows MaterialIcon search in search input area', () => {
    render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);

    expect(screen.getByTestId('material-icon-search')).toBeInTheDocument();
  });

  it('renders without errors as a smoke test (THEME-05)', () => {
    const devices = [
      mockDevice({ id: 'dev-1', status: 'up' }),
      mockDevice({ id: 'dev-2', status: 'down' }),
      mockDevice({ id: 'dev-3', status: 'probing' }),
      mockDevice({ id: 'dev-4', status: 'unknown' }),
    ];
    const { container } = render(<Dashboard devices={devices} areas={[]} snapshot={null} />);
    expect(container.firstChild).toBeTruthy();
    expect(container.querySelector('.transition-colors')).toBeTruthy();
  });

  it('does not keep no-ip virtual nodes in the down filter bucket', () => {
    const devices = [
      mockDevice({ id: 'dev-down', hostname: 'router-down', status: 'down' }),
      mockDevice({
        id: 'dev-virtual',
        hostname: 'virtual-cloud',
        device_type: 'virtual',
        ip: '',
        status: 'down',
      }),
    ];

    render(<Dashboard devices={devices} areas={[]} snapshot={null} />);

    fireEvent.click(screen.getByText('Status option Down'));

    expect(screen.getByText('router-down')).toBeInTheDocument();
    expect(screen.queryByText('virtual-cloud')).toBeNull();
  });

  it('searches using row-model fields instead of raw device fields', () => {
    const devices = [mockDevice({ hostname: 'router-01', sys_name: 'router-01' })];

    render(<Dashboard devices={devices} areas={[]} snapshot={null} />);

    fireEvent.change(screen.getByPlaceholderText('Search devices...'), {
      target: { value: '10.0.0.1' },
    });

    expect(screen.getByText('router-01')).toBeInTheDocument();
  });

  it('uses the selected map area from navigation as the active table area filter', () => {
    const devices = [
      mockDevice({ id: 'dev-1', hostname: 'router-01', area_ids: ['map-area-1'] }),
      mockDevice({
        id: 'dev-2',
        hostname: 'switch-01',
        ip: '10.0.0.2',
        area_ids: ['map-area-2'],
      }),
    ];

    render(
      <Dashboard
        devices={devices}
        areas={[
          {
            id: 'map-area-1',
            name: 'Map Local Area',
            description: '',
            color: '#2979FF',
            device_count: 1,
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
          },
          {
            id: 'map-area-2',
            name: 'Access Ring',
            description: '',
            color: '#00E676',
            device_count: 1,
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
          },
        ]}
        snapshot={null}
        selectedAreaId="map-area-1"
        onAreaSelect={vi.fn()}
      />,
    );

    expect(screen.getByTestId('filter-select-area')).toHaveAttribute('data-value', 'map-area-1');
    expect(screen.getByText('router-01')).toBeInTheDocument();
    expect(screen.queryByText('switch-01')).toBeNull();
  });

  it('guards against stale fetchDeviceCredentialProfiles responses using sequence ref', async () => {
    let resolveFirst!: (value: unknown) => void;
    const firstPromise = new Promise((res) => {
      resolveFirst = res;
    });

    apiMocks.fetchDeviceCredentialProfiles
      .mockReturnValueOnce(firstPromise)
      .mockResolvedValueOnce([
        { profile_id: 'profile-dev2', name: 'Dev 2 Admin', role: 'Admin', is_winbox: false },
      ]);

    const devices = [
      mockDevice({ id: 'dev-1', hostname: 'router-01' }),
      mockDevice({ id: 'dev-2', hostname: 'router-02' }),
    ];

    render(<Dashboard devices={devices} areas={[]} snapshot={null} />);

    // Click dev-1 first (starts slow fetch)
    fireEvent.click(screen.getByRole('button', { name: 'SSH credentials router-01' }));
    expect(screen.getByTestId('ssh-form')).toHaveAttribute('data-device-id', 'dev-1');
    expect(screen.getByTestId('ssh-form')).toHaveAttribute('data-current-profile-id', '');

    // Quickly switch to dev-2 (starts fast fetch)
    fireEvent.click(screen.getByRole('button', { name: 'SSH credentials router-02' }));
    expect(screen.getByTestId('ssh-form')).toHaveAttribute('data-device-id', 'dev-2');

    await waitFor(() =>
      expect(screen.getByTestId('ssh-form')).toHaveAttribute(
        'data-current-profile-id',
        'profile-dev2',
      ),
    );

    // Now resolve dev-1's fetch late
    resolveFirst([
      { profile_id: 'profile-stale', name: 'Stale Profile', role: 'Admin', is_winbox: false },
    ]);
    await firstPromise;

    // Must still be profile-dev2, not overridden by dev-1's stale response
    expect(screen.getByTestId('ssh-form')).toHaveAttribute(
      'data-current-profile-id',
      'profile-dev2',
    );
  });

  it('filters devices with polling disabled via the Polling off status option (F-19)', () => {
    const devices = [
      mockDevice({ id: 'dev-up', hostname: 'router-up', status: 'up', polling_enabled: true }),
      mockDevice({
        id: 'dev-off',
        hostname: 'router-polling-off',
        status: 'up',
        polling_enabled: false,
      }),
    ];

    render(<Dashboard devices={devices} areas={[]} snapshot={null} />);

    fireEvent.click(screen.getByText('Status option Polling off'));

    expect(screen.getByText('router-polling-off')).toBeInTheDocument();
    expect(screen.queryByText('router-up')).toBeNull();
  });

  it('hides the Area filter dropdown in unassigned scope (F-36)', async () => {
    apiMocks.fetchOrphanDevices.mockResolvedValue([
      mockDevice({ id: 'orphan-1', hostname: 'orphan-01' }),
    ]);

    render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);
    expect(screen.getByTestId('filter-select-area')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Show unassigned devices' }));
    expect(await screen.findByText('orphan-01')).toBeInTheDocument();
    expect(screen.queryByTestId('filter-select-area')).not.toBeInTheDocument();
  });

  it('invalidates stale fetchDeviceCredentialProfiles after onProfileChanged (F-05)', async () => {
    let resolveInitial!: (value: unknown) => void;
    const initialPromise = new Promise((res) => {
      resolveInitial = res;
    });
    apiMocks.fetchDeviceCredentialProfiles.mockReturnValueOnce(initialPromise);

    render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);
    fireEvent.click(screen.getByRole('button', { name: 'SSH credentials router-01' }));

    // User saves a profile before the initial fetch settles
    fireEvent.click(screen.getByRole('button', { name: 'Save mocked SSH profile' }));
    expect(screen.getByTestId('ssh-form')).toHaveAttribute(
      'data-current-profile-id',
      'profile-saved',
    );

    // Late initial response must not clobber the user's saved profile
    resolveInitial([{ profile_id: 'profile-stale', name: 'Old', role: 'Admin', is_winbox: false }]);
    await initialPromise;

    expect(screen.getByTestId('ssh-form')).toHaveAttribute(
      'data-current-profile-id',
      'profile-saved',
    );
  });

  it('closes SidePanel when an open orphan device is deleted and guards duplicate delete clicks (F-32)', async () => {
    let resolveDelete!: () => void;
    const deletePromise = new Promise<void>((res) => {
      resolveDelete = res;
    });
    const orphan = mockDevice({ id: 'orphan-1', hostname: 'orphan-01' });
    apiMocks.fetchOrphanDevices.mockResolvedValue([orphan]);
    apiMocks.deleteDevice.mockReturnValueOnce(deletePromise);

    render(<Dashboard devices={[mockDevice()]} areas={[]} snapshot={null} />);
    fireEvent.click(screen.getByRole('button', { name: 'Show unassigned devices' }));
    expect(await screen.findByText('orphan-01')).toBeInTheDocument();

    // Open SidePanel for orphan-1
    fireEvent.click(screen.getByRole('button', { name: 'SSH credentials orphan-01' }));
    expect(screen.getByTestId('side-panel')).toBeInTheDocument();

    // Open delete modal and dismiss once with Escape to verify ModalDialog semantics
    fireEvent.click(screen.getByRole('button', { name: 'Delete permanently orphan-01' }));
    expect(screen.getByRole('dialog', { name: 'Delete device permanently' })).toBeInTheDocument();
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Delete device permanently' })).toBeNull();

    // Reopen and click delete twice rapidly
    fireEvent.click(screen.getByRole('button', { name: 'Delete permanently orphan-01' }));
    const confirmBtn = screen.getByRole('button', { name: 'Delete permanently' });
    fireEvent.click(confirmBtn);
    fireEvent.click(confirmBtn);
    expect(apiMocks.deleteDevice).toHaveBeenCalledTimes(1);

    resolveDelete();
    await waitFor(() => {
      expect(screen.queryByTestId('side-panel')).not.toBeInTheDocument();
    });
  });
});
