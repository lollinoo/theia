/**
 * Exercises runtime device rows operations dashboard behavior so refactors preserve the documented contract.
 */
import { describe, expect, it } from 'vitest';

import type { Area, Device } from '../../types/api';
import type { DeviceRuntimeDTO, SnapshotPayload } from '../../types/metrics';
import { runSessionResetHandlers } from '../../utils/sessionReset';
import {
  applyRuntimeOverlayToDeviceRows,
  buildRuntimeDeviceRows,
  buildStaticDeviceRows,
  getCachedOsVersion,
  osVersionCache,
} from './runtimeDeviceRows';

function mockDevice(overrides: Partial<Device> = {}): Device {
  return {
    id: 'dev-1',
    hostname: 'router-01',
    ip: '10.0.0.1',
    device_type: 'router',
    poll_class: 'standard',
    poll_interval_override: null,
    status: 'up',
    sys_name: 'router-01',
    sys_descr: 'RouterOS 7.14.3',
    hardware_model: 'RB4011',
    vendor: 'mikrotik',
    managed: true,
    interfaces: [],
    area_ids: [],
    backup_supported: true,
    metrics_source: 'snmp',
    prometheus_label_name: 'instance',
    prometheus_label_value: '10.0.0.1:9100',
    ...overrides,
  };
}

describe('runtimeDeviceRows', () => {
  function mockRuntimeDevice(overrides: Partial<DeviceRuntimeDTO> = {}): DeviceRuntimeDTO {
    return {
      device_id: 'dev-1',
      operational_status: 'up',
      reachability: 'up',
      health: 'healthy',
      freshness: 'fresh',
      primary_reason: 'ok',
      metrics_status: 'available',
      metrics_reason: 'ok',
      alert_status: 'normal',
      firing_alert_count: 0,
      last_collected_at: '2026-04-20T12:00:00Z',
      last_polled_at: '2026-04-20T12:00:00Z',
      expected_poll_interval_seconds: 60,
      cpu_percent: 10,
      mem_percent: 22,
      temp_celsius: null,
      uptime_secs: 7200,
      ...overrides,
    };
  }

  it('builds row uptime and status from normalized runtime devices', () => {
    const rows = buildRuntimeDeviceRows({
      devices: [mockDevice({ status: 'down' })],
      snapshot: {
        devices: {
          'dev-1': mockRuntimeDevice({ operational_status: 'up' }),
        },
        links: {},
      } satisfies SnapshotPayload,
    });

    expect(rows[0]?.statusState.label).toBe('Up');
    expect(rows[0]?.uptimeLabel).toBe('2h');
  });

  it('prefers normalized runtime down status over inventory status', () => {
    const rows = buildRuntimeDeviceRows({
      devices: [mockDevice({ status: 'up' })],
      snapshot: {
        devices: {
          'dev-1': mockRuntimeDevice({
            operational_status: 'down',
            primary_reason: 'device_unreachable',
            metrics_status: 'unavailable',
            metrics_reason: 'device_unreachable',
          }),
        },
        links: {},
      } satisfies SnapshotPayload,
    });

    expect(rows[0]?.statusState.label).toBe('Down');
    expect(rows[0]?.uptimeLabel).toBeNull();
  });

  it('keeps inventory status only when normalized runtime omits the device', () => {
    const rows = buildRuntimeDeviceRows({
      devices: [mockDevice({ status: 'down' })],
      snapshot: {
        devices: {},
        links: {},
      } satisfies SnapshotPayload,
    });

    expect(rows[0]?.device.status).toBe('down');
    expect(rows[0]?.statusState.label).toBe('Down');
    expect(rows[0]?.uptimeLabel).toBeNull();
  });

  it('preserves normalized unmonitored status in dashboard rows', () => {
    const rows = buildRuntimeDeviceRows({
      devices: [mockDevice({ status: 'up', ip: '10.0.0.1', device_type: 'router' })],
      snapshot: {
        devices: {
          'dev-1': mockRuntimeDevice({
            operational_status: 'unmonitored',
            reachability: 'unmonitored',
            freshness: 'unmonitored',
            metrics_status: 'unmonitored',
            metrics_reason: 'unmonitored',
            primary_reason: 'unmonitored',
            uptime_secs: null,
          }),
        },
        links: {},
      } satisfies SnapshotPayload,
    });

    expect(rows[0]?.statusState.dotStatus).toBe('unmonitored');
    expect(rows[0]?.statusState.label).toBe('Unmonitored');
    expect(rows[0]?.uptimeLabel).toBeNull();
  });

  it('builds presentation and sort fields on the row model', () => {
    const rows = buildRuntimeDeviceRows({
      devices: [
        mockDevice({
          hostname: 'edge-01',
          ip: '10.10.10.1',
          device_type: 'switch',
          sys_name: 'edge-core-01',
          sys_descr: 'RouterOS RB5009 7.15.1',
          hardware_model: 'Unknown',
          vendor: 'mikrotik',
          area_ids: ['area-1'],
        }),
      ],
      snapshot: null,
    });

    expect(rows[0]).toMatchObject({
      id: 'dev-1',
      hostname: 'edge-01',
      ip: '10.10.10.1',
      deviceType: 'switch',
      sysName: 'edge-core-01',
      vendor: 'mikrotik',
      areaIds: ['area-1'],
      modelLabel: 'RouterOS RB5009 7.15.1',
      areaSortName: '',
      statusSortLabel: 'up',
      searchText: 'edge-01 10.10.10.1 edge-core-01 edge-core-01',
    });
    expect(rows[0]?.osVersion).toBe('RouterOS 7.15.1');
  });

  it('reuses previous row references when runtime status and uptime are unchanged across snapshots (F-15)', () => {
    const areaMap = new Map<string, Area>([
      [
        'area-1',
        {
          id: 'area-1',
          name: 'Core',
          description: '',
          color: '#00E676',
          device_count: 2,
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
        },
      ],
    ]);
    const devices = [
      mockDevice({ id: 'dev-1', hostname: 'router-01', area_ids: ['area-1'] }),
      mockDevice({ id: 'dev-2', hostname: 'router-02', area_ids: ['area-1'] }),
    ];
    const staticRows = buildStaticDeviceRows(devices, areaMap);
    const snapshotA: SnapshotPayload = {
      devices: {
        'dev-1': mockRuntimeDevice({ device_id: 'dev-1', cpu_percent: 10, uptime_secs: 7200 }),
        'dev-2': mockRuntimeDevice({ device_id: 'dev-2', cpu_percent: 20, uptime_secs: 3600 }),
      },
      links: {},
    };
    const firstRows = applyRuntimeOverlayToDeviceRows(staticRows, snapshotA);
    const prevById = new Map(firstRows.map((row) => [row.id, row]));

    // CPU-only delta on dev-1 and status change on dev-2
    const snapshotB: SnapshotPayload = {
      devices: {
        'dev-1': mockRuntimeDevice({ device_id: 'dev-1', cpu_percent: 85, uptime_secs: 7200 }),
        'dev-2': mockRuntimeDevice({
          device_id: 'dev-2',
          operational_status: 'down',
          uptime_secs: null,
        }),
      },
      links: {},
    };
    const secondRows = applyRuntimeOverlayToDeviceRows(staticRows, snapshotB, prevById);

    expect(secondRows[0]).toBe(firstRows[0]);
    expect(secondRows[0]?.areaSortName).toBe('Core');
    expect(secondRows[1]).not.toBe(firstRows[1]);
    expect(secondRows[1]?.statusState.dotStatus).toBe('down');
  });

  it('caches resolved OS version in osVersionCache across repeated calls', () => {
    osVersionCache.clear();
    const sysDescr = 'RouterOS 7.14.3';

    const first = getCachedOsVersion(undefined, sysDescr);
    expect(first).toBe('RouterOS 7.14.3');
    expect(osVersionCache.has(sysDescr)).toBe(true);

    const second = getCachedOsVersion(undefined, sysDescr);
    expect(second).toBe('RouterOS 7.14.3');
  });

  it('FIFO-evicts only the oldest osVersionCache entry at the 2000 limit and clears on session reset (F-36)', () => {
    osVersionCache.clear();
    for (let i = 0; i < 2000; i++) {
      osVersionCache.set(`dummy-${i}`, `v${i}`);
    }
    expect(osVersionCache.size).toBe(2000);

    const result = getCachedOsVersion(undefined, 'RouterOS 7.15.1');
    expect(result).toBe('RouterOS 7.15.1');
    expect(osVersionCache.size).toBe(2000);
    expect(osVersionCache.has('dummy-0')).toBe(false);
    expect(osVersionCache.has('dummy-1')).toBe(true);
    expect(osVersionCache.get('RouterOS 7.15.1')).toBe('RouterOS 7.15.1');

    runSessionResetHandlers();
    expect(osVersionCache.size).toBe(0);
  });
});
