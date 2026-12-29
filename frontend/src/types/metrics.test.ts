/**
 * Exercises metrics type-contract behavior so refactors preserve the documented contract.
 */
import { describe, expect, it } from 'vitest';
import {
  type AlertDTO,
  alertStatusForDevice,
  buildAlertStatusByDeviceMap,
  type DeviceRuntimeDTO,
  isSafeRuntimeVersion,
  type LinkRuntimeDTO,
  mergeRuntimeDeltaPatch,
  mergeSnapshotDelta,
  parseDeviceRuntime,
  parseLinkRuntime,
  parseWSMessage,
  type ReadyWSMessage,
  type ResyncRequiredWSMessage,
  type RuntimeDeltaEnvelopePayload,
  type SnapshotDeltaEnvelopePayload,
  type SnapshotEnvelopePayload,
  type SnapshotPayload,
} from './metrics';

function makeDeviceRuntime(overrides: Partial<DeviceRuntimeDTO> = {}): DeviceRuntimeDTO {
  return {
    device_id: 'dev-1',
    operational_status: 'up',
    primary_health: 'up_fresh',
    runtime_flags: [],
    field_states: { uptime: 'ok', cpu: 'ok', memory: 'ok' },
    network_reachable: 'true',
    snmp_reachable: 'true',
    reachability: 'up',
    health: 'healthy',
    freshness: 'fresh',
    primary_reason: 'ok',
    metrics_status: 'available',
    metrics_reason: 'ok',
    alert_status: 'normal',
    firing_alert_count: 0,
    last_collected_at: '2026-01-01T00:00:00Z',
    last_polled_at: '2026-01-01T00:00:00Z',
    expected_poll_interval_seconds: 30,
    cpu_percent: 50,
    mem_percent: 25,
    temp_celsius: 55,
    uptime_secs: 86400,
    ...overrides,
  };
}

function makeLinkRuntime(overrides: Partial<LinkRuntimeDTO> = {}): LinkRuntimeDTO {
  return {
    link_id: 'link-1',
    source_device_id: 'dev-1',
    target_device_id: 'dev-2',
    source_if_name: 'ether1',
    target_if_name: 'ether2',
    metrics_status: 'available',
    metrics_reason: 'ok',
    last_collected_at: '2026-01-01T00:00:00Z',
    tx_bps: 100,
    rx_bps: 200,
    utilization: 0.1,
    ...overrides,
  };
}

function makeSnapshot(overrides: Partial<SnapshotPayload> = {}): SnapshotPayload {
  return {
    devices: {},
    links: {},
    ...overrides,
  };
}

describe('parseWSMessage', () => {
  it('parses ready handshake payloads', () => {
    const message = parseWSMessage({
      type: 'ready',
      payload: {
        runtime_version: 42,
        runtime_identity: 'rt-sha256:abc',
        alert_version: 7,
      },
    });

    expect(message).toEqual({
      type: 'ready',
      payload: {
        runtime_version: 42,
        runtime_identity: 'rt-sha256:abc',
        alert_version: 7,
      },
    });
  });

  it('parses optional recovery metadata on ready handshake payloads', () => {
    const message = parseWSMessage({
      type: 'ready',
      payload: {
        runtime_version: 42,
        runtime_stream_id: 'runtime-stream-1',
        runtime_identity: 'rt-sha256:abc',
        alert_version: 7,
        sync_mode: 'replay',
      },
    });

    expect(message).toEqual({
      type: 'ready',
      payload: {
        runtime_version: 42,
        runtime_stream_id: 'runtime-stream-1',
        runtime_identity: 'rt-sha256:abc',
        alert_version: 7,
        sync_mode: 'replay',
      },
    });
  });

  it('parses optional runtime stream IDs on snapshot and runtime delta payloads', () => {
    const snapshot = parseWSMessage({
      type: 'snapshot',
      payload: {
        version: 7,
        runtime_stream_id: 'runtime-stream-1',
        snapshot: { devices: {}, links: {} },
      },
    });
    const delta = parseWSMessage({
      type: 'runtime_delta',
      payload: {
        base_version: 7,
        version: 8,
        runtime_stream_id: 'runtime-stream-1',
        delta: { devices: {}, links: {} },
      },
    });

    expect(
      (snapshot as { payload: { runtime_stream_id?: string } }).payload.runtime_stream_id,
    ).toBe('runtime-stream-1');
    expect((delta as { payload: { runtime_stream_id?: string } }).payload.runtime_stream_id).toBe(
      'runtime-stream-1',
    );
  });

  it('strictly parses runtime replay payloads', () => {
    const message = parseWSMessage({
      type: 'runtime_replay',
      payload: {
        from_version: 7,
        version: 9,
        runtime_stream_id: 'runtime-stream-1',
        delta: {
          devices: {
            'dev-1': {
              device_id: 'dev-1',
              cpu_percent: 42.5,
            },
          },
          links: {},
        },
      },
    });

    expect(message).toEqual({
      type: 'runtime_replay',
      payload: {
        from_version: 7,
        version: 9,
        runtime_stream_id: 'runtime-stream-1',
        delta: {
          devices: {
            'dev-1': {
              device_id: 'dev-1',
              cpu_percent: 42.5,
            },
          },
          links: {},
        },
      },
    });
  });

  it.each([
    ['missing from version', 'from_version', undefined],
    ['negative from version', 'from_version', -1],
    ['fractional from version', 'from_version', 1.5],
    ['non-finite from version', 'from_version', Number.POSITIVE_INFINITY],
    ['unsafe from version', 'from_version', Number.MAX_SAFE_INTEGER + 1],
    ['missing target version', 'version', undefined],
    ['negative target version', 'version', -1],
    ['fractional target version', 'version', 2.5],
    ['non-finite target version', 'version', Number.NaN],
    ['unsafe target version', 'version', Number.MAX_SAFE_INTEGER + 1],
  ])('rejects runtime replay with %s', (_name, field, invalidValue) => {
    const payload: Record<string, unknown> = {
      from_version: 7,
      version: 9,
      runtime_stream_id: 'runtime-stream-1',
      delta: { devices: {}, links: {} },
    };
    if (invalidValue === undefined) {
      delete payload[field];
    } else {
      payload[field] = invalidValue;
    }

    expect(() => parseWSMessage({ type: 'runtime_replay', payload })).toThrow();
  });

  it('rejects runtime replay with a reversed version range', () => {
    expect(() =>
      parseWSMessage({
        type: 'runtime_replay',
        payload: {
          from_version: 10,
          version: 9,
          runtime_stream_id: 'runtime-stream-1',
          delta: { devices: {}, links: {} },
        },
      }),
    ).toThrow();
  });

  it.each([
    ['missing stream ID', { from_version: 7, version: 9, delta: { devices: {}, links: {} } }],
    [
      'empty stream ID',
      {
        from_version: 7,
        version: 9,
        runtime_stream_id: '',
        delta: { devices: {}, links: {} },
      },
    ],
    ['missing delta', { from_version: 7, version: 9, runtime_stream_id: 'runtime-stream-1' }],
  ])('rejects runtime replay with %s', (_name, payload) => {
    expect(() => parseWSMessage({ type: 'runtime_replay', payload })).toThrow();
  });

  it('parses optional stream recovery metadata on resync markers', () => {
    const message = parseWSMessage({
      type: 'resync_required',
      payload: {
        scope: 'overview',
        reason: 'client_resync_scheduled',
        strategy: 'stream',
        target_version: 9,
        runtime_stream_id: 'runtime-stream-1',
      },
    });

    expect(message).toEqual({
      type: 'resync_required',
      payload: {
        scope: 'overview',
        reason: 'client_resync_scheduled',
        strategy: 'stream',
        target_version: 9,
        runtime_stream_id: 'runtime-stream-1',
      },
    });
  });

  it('preserves legacy server payloads without recovery metadata', () => {
    expect(
      parseWSMessage({
        type: 'resync_required',
        payload: { scope: 'overview', reason: 'client_resync_scheduled' },
      }),
    ).toEqual({
      type: 'resync_required',
      payload: { scope: 'overview', reason: 'client_resync_scheduled' },
    });
  });

  it('preserves polling health queue details and warnings', () => {
    const message = parseWSMessage({
      type: 'polling_health_changed',
      payload: {
        essential_overloaded: false,
        degraded_risk: true,
        essential_queue_lag_seconds: 12.5,
        deadline_miss_total: 3,
        active_workers: 64,
        configured_workers: 64,
        queues: {
          performance: {
            ready_depth: 9,
            lag_seconds: 125.5,
            active_workers: 32,
            configured_workers: 32,
          },
        },
        warnings: [
          {
            code: 'estimated_workers_exceeded',
            message: 'estimated essential worker demand exceeds configured workers',
          },
        ],
      },
    });

    expect(message.type).toBe('polling_health_changed');
    if (message.type !== 'polling_health_changed') {
      throw new Error(`unexpected message type ${message.type}`);
    }
    expect(message.payload.queues?.performance.ready_depth).toBe(9);
    expect(message.payload.queues?.performance.lag_seconds).toBe(125.5);
    expect(message.payload.warnings?.[0]?.code).toBe('estimated_workers_exceeded');
  });

  it('parses a versioned snapshot_delta envelope with normalized runtime records', () => {
    const message = parseWSMessage({
      type: 'snapshot_delta',
      payload: {
        base_version: 10,
        version: 11,
        delta: {
          devices: {
            'dev-1': makeDeviceRuntime({ cpu_percent: 90 }),
          },
          links: {},
        },
      },
    });

    const payload = (message as { type: 'snapshot_delta'; payload: SnapshotDeltaEnvelopePayload })
      .payload;
    expect(payload.base_version).toBe(10);
    expect(payload.version).toBe(11);
    expect(payload.delta.devices['dev-1'].cpu_percent).toBe(90);
  });

  it('parses runtime_delta with polling runtime fields', () => {
    const message = parseWSMessage({
      type: 'runtime_delta',
      payload: {
        base_version: 1,
        version: 2,
        delta: {
          devices: {
            'dev-1': {
              device_id: 'dev-1',
              operational_status: 'up',
              primary_health: 'snmp_degraded',
              runtime_flags: ['deadline_missed', 'partial_telemetry'],
              field_states: { uptime: 'ok', cpu: 'missing', memory: 'ok' },
              network_reachable: 'true',
              snmp_reachable: 'false',
              reachability: 'soft_down',
              health: 'unknown',
              freshness: 'fresh',
              primary_reason: 'ok',
              metrics_status: 'partial',
              metrics_reason: 'ok',
              alert_status: 'normal',
              firing_alert_count: 0,
              last_collected_at: null,
              last_polled_at: '2026-04-24T10:00:00Z',
              expected_poll_interval_seconds: 10,
              cpu_percent: null,
              mem_percent: 42,
              temp_celsius: null,
              uptime_secs: 123,
            },
          },
          links: {},
        },
      },
    });

    expect(message.type).toBe('runtime_delta');
  });

  it('parses runtime_delta with partial runtime patches', () => {
    const message = parseWSMessage({
      type: 'runtime_delta',
      payload: {
        base_version: 1,
        version: 2,
        delta: {
          devices: {
            'dev-1': {
              device_id: 'dev-1',
              cpu_percent: null,
            },
          },
          links: {
            'link-1': {
              link_id: 'link-1',
              rx_bps: 250,
            },
          },
        },
      },
    });

    const payload = (message as { type: 'runtime_delta'; payload: RuntimeDeltaEnvelopePayload })
      .payload;
    expect(payload.delta.devices['dev-1']).toEqual({
      device_id: 'dev-1',
      cpu_percent: null,
    });
    expect(payload.delta.links['link-1']).toEqual({
      link_id: 'link-1',
      rx_bps: 250,
    });
  });

  it('parses runtime_delta patches that clear runtime flags', () => {
    const message = parseWSMessage({
      type: 'runtime_delta',
      payload: {
        base_version: 1,
        version: 2,
        delta: {
          devices: {
            'dev-1': {
              device_id: 'dev-1',
              runtime_flags: null,
            },
          },
          links: {},
        },
      },
    });

    const payload = (message as { type: 'runtime_delta'; payload: RuntimeDeltaEnvelopePayload })
      .payload;
    expect(payload.delta.devices['dev-1']).toEqual({
      device_id: 'dev-1',
      runtime_flags: [],
    });
  });

  it('parses a sparse snapshot_delta payload without a versioned envelope', () => {
    const message = parseWSMessage({
      type: 'snapshot_delta',
      payload: {
        devices: {
          'dev-1': makeDeviceRuntime({ metrics_reason: 'awaiting_poll' }),
        },
        links: {},
      },
    });

    const payload = (message as { type: 'snapshot_delta'; payload: SnapshotDeltaEnvelopePayload })
      .payload;
    expect(payload.delta.devices['dev-1'].metrics_reason).toBe('awaiting_poll');
  });

  it('still parses versioned snapshot envelopes', () => {
    const message = parseWSMessage({
      type: 'snapshot',
      payload: {
        version: 7,
        snapshot: {
          devices: {
            'dev-1': makeDeviceRuntime(),
          },
          links: {},
        },
      },
    });

    const payload = (message as { type: 'snapshot'; payload: SnapshotEnvelopePayload }).payload;
    expect(payload.version).toBe(7);
    expect(payload.snapshot.devices['dev-1'].device_id).toBe('dev-1');
  });

  it('still parses non-versioned snapshot envelopes', () => {
    const message = parseWSMessage({
      type: 'snapshot',
      payload: {
        devices: {
          'dev-1': makeDeviceRuntime({ operational_status: 'unknown' }),
        },
        links: {},
      },
    });

    const payload = (message as { type: 'snapshot'; payload: SnapshotEnvelopePayload }).payload;
    expect(payload.version).toBeNull();
    expect(payload.snapshot.devices['dev-1'].operational_status).toBe('unknown');
  });

  it('accepts a legacy single alert object payload', () => {
    const message = parseWSMessage({
      type: 'alert',
      payload: {
        device_id: 'dev-1',
        severity: 'critical',
        alert_name: 'DeviceDown',
        state: 'firing',
        summary: 'device down',
      },
    });

    expect(message.type).toBe('alert');
    expect(
      (message as { type: 'alert'; payload: { alerts: Array<{ summary: string }> } }).payload
        .alerts[0].summary,
    ).toBe('device down');
  });

  it('rejects malformed alert records inside an alert envelope', () => {
    expect(() =>
      parseWSMessage({
        type: 'alert',
        payload: {
          version: 4,
          alerts: [
            {
              device_id: 'dev-1',
              severity: 'critical',
              alert_name: 'DeviceDown',
              state: 'firing',
            },
          ],
        },
      }),
    ).toThrow('invalid alert payload');
  });

  it('accepts alert records with an empty summary string', () => {
    const message = parseWSMessage({
      type: 'alert',
      payload: {
        version: 4,
        alerts: [
          {
            device_id: 'dev-1',
            severity: 'critical',
            alert_name: 'DeviceDown',
            state: 'firing',
            summary: '',
          },
        ],
      },
    });

    expect(message.type).toBe('alert');
    expect(
      (message as { type: 'alert'; payload: { alerts: Array<{ summary: string }> } }).payload
        .alerts[0].summary,
    ).toBe('');
  });

  it('accepts versioned alert envelopes with alerts set to null', () => {
    const message = parseWSMessage({
      type: 'alert',
      payload: {
        version: 4,
        alerts: null,
      },
    });

    expect(message.type).toBe('alert');
    expect(
      (message as { type: 'alert'; payload: { version?: number; alerts: unknown[] } }).payload,
    ).toEqual({
      version: 4,
      alerts: [],
    });
  });

  it.each([-1, 1.5, Number.NaN, Number.POSITIVE_INFINITY, Number.MAX_SAFE_INTEGER + 1])(
    'ignores invalid runtime/alert version %s across optional websocket envelopes',
    (invalidVersion) => {
      const ready = parseWSMessage({
        type: 'ready',
        payload: {
          runtime_version: invalidVersion,
          alert_version: invalidVersion,
        },
      }) as ReadyWSMessage;
      expect(ready.payload.runtime_version).toBeUndefined();
      expect(ready.payload.alert_version).toBeUndefined();

      const snapshot = parseWSMessage({
        type: 'snapshot',
        payload: {
          version: invalidVersion,
          snapshot: { devices: {}, links: {} },
        },
      }) as { payload: SnapshotEnvelopePayload };
      expect(snapshot.payload.version).toBeNull();

      expect(() =>
        parseWSMessage({
          type: 'snapshot_delta',
          payload: {
            base_version: invalidVersion,
            version: invalidVersion,
            delta: { devices: {}, links: {} },
          },
        }),
      ).toThrow('invalid snapshot delta base_version');

      expect(() =>
        parseWSMessage({
          type: 'runtime_delta',
          payload: {
            base_version: invalidVersion,
            version: invalidVersion,
            delta: { devices: {}, links: {} },
          },
        }),
      ).toThrow('invalid runtime delta base_version');

      const resync = parseWSMessage({
        type: 'resync_required',
        payload: {
          scope: 'overview',
          reason: 'state_changes_dropped',
          strategy: 'stream',
          target_version: invalidVersion,
        },
      }) as ResyncRequiredWSMessage;
      expect(resync.payload.target_version).toBeUndefined();

      const alert = parseWSMessage({
        type: 'alert',
        payload: {
          version: invalidVersion,
          alerts: [],
        },
      }) as { payload: { version?: number; alerts: AlertDTO[] } };
      expect(alert.payload.version).toBeUndefined();

      const nullAlert = parseWSMessage({
        type: 'alert',
        payload: {
          version: invalidVersion,
          alerts: null,
        },
      }) as { payload: { version?: number; alerts: AlertDTO[] } };
      expect(nullAlert.payload.version).toBeUndefined();
    },
  );
});

describe('isSafeRuntimeVersion', () => {
  it('accepts non-negative safe integers and rejects invalid values', () => {
    expect(isSafeRuntimeVersion(0)).toBe(true);
    expect(isSafeRuntimeVersion(42)).toBe(true);
    expect(isSafeRuntimeVersion(Number.MAX_SAFE_INTEGER)).toBe(true);

    expect(isSafeRuntimeVersion(-1)).toBe(false);
    expect(isSafeRuntimeVersion(1.5)).toBe(false);
    expect(isSafeRuntimeVersion(Number.NaN)).toBe(false);
    expect(isSafeRuntimeVersion(Number.POSITIVE_INFINITY)).toBe(false);
    expect(isSafeRuntimeVersion(Number.MAX_SAFE_INTEGER + 1)).toBe(false);
    expect(isSafeRuntimeVersion('42')).toBe(false);
    expect(isSafeRuntimeVersion(null)).toBe(false);
    expect(isSafeRuntimeVersion(undefined)).toBe(false);
  });
});

describe('mergeSnapshotDelta', () => {
  it('replaces atomic device records only for device keys present in the delta', () => {
    const existing = makeSnapshot({
      devices: {
        'dev-1': makeDeviceRuntime(),
        'dev-2': makeDeviceRuntime({
          device_id: 'dev-2',
          cpu_percent: 75,
          mem_percent: 35,
        }),
      },
    });
    const delta = makeSnapshot({
      devices: {
        'dev-1': makeDeviceRuntime({
          cpu_percent: 90,
          mem_percent: null,
          temp_celsius: null,
          uptime_secs: null,
          last_collected_at: '2026-01-01T00:01:00Z',
          last_polled_at: null,
          expected_poll_interval_seconds: null,
          metrics_status: 'partial',
          metrics_reason: 'no_data',
        }),
      },
    });

    const result = mergeSnapshotDelta(existing, delta);

    expect(result.devices['dev-1']).toEqual(delta.devices['dev-1']);
    expect(result.devices['dev-2']).toEqual(existing.devices['dev-2']);
  });

  it('replaces atomic link records only for link keys present in the delta', () => {
    const existing = makeSnapshot({
      links: {
        'link-1': makeLinkRuntime(),
        'link-2': makeLinkRuntime({
          link_id: 'link-2',
          source_device_id: 'dev-3',
          target_device_id: 'dev-4',
          source_if_name: 'ether3',
          target_if_name: 'ether4',
          tx_bps: 300,
          rx_bps: 400,
          utilization: 0.2,
        }),
      },
    });
    const delta = makeSnapshot({
      links: {
        'link-1': makeLinkRuntime({
          tx_bps: null,
          rx_bps: 250,
          utilization: null,
          metrics_status: 'unavailable',
          metrics_reason: 'upstream_unavailable',
          last_collected_at: null,
        }),
      },
    });

    const result = mergeSnapshotDelta(existing, delta);

    expect(result.links['link-1']).toEqual(delta.links['link-1']);
    expect(result.links['link-2']).toEqual(existing.links['link-2']);
  });

  it('preserves explicit null values when replacing runtime records', () => {
    const existing = makeSnapshot({
      devices: {
        'dev-1': makeDeviceRuntime({
          cpu_percent: 50,
          temp_celsius: 55,
          last_polled_at: '2026-01-01T00:00:00Z',
        }),
      },
    });
    const delta = makeSnapshot({
      devices: {
        'dev-1': makeDeviceRuntime({
          cpu_percent: null,
          mem_percent: null,
          temp_celsius: null,
          uptime_secs: null,
          last_collected_at: null,
          last_polled_at: null,
          expected_poll_interval_seconds: null,
          metrics_status: 'unavailable',
          metrics_reason: 'stale',
        }),
      },
    });

    const result = mergeSnapshotDelta(existing, delta);

    expect(result.devices['dev-1']).toEqual(delta.devices['dev-1']);
    expect(result.devices['dev-1'].last_polled_at).toBeNull();
    expect(result.devices['dev-1'].cpu_percent).toBeNull();
  });

  it('returns the existing snapshot reference unchanged for empty deltas', () => {
    const existing = makeSnapshot({
      devices: { 'dev-1': makeDeviceRuntime() },
      links: { 'link-1': makeLinkRuntime() },
    });

    expect(mergeSnapshotDelta(existing, makeSnapshot())).toBe(existing);
  });

  it('preserves untouched sub-map references when only one side of the delta is populated', () => {
    const existing = makeSnapshot({
      devices: { 'dev-1': makeDeviceRuntime() },
      links: { 'link-1': makeLinkRuntime() },
    });

    const deviceOnly = mergeSnapshotDelta(
      existing,
      makeSnapshot({ devices: { 'dev-1': makeDeviceRuntime({ cpu_percent: 80 }) } }),
    );
    expect(deviceOnly).not.toBe(existing);
    expect(deviceOnly.links).toBe(existing.links);

    const linkOnly = mergeSnapshotDelta(
      existing,
      makeSnapshot({ links: { 'link-1': makeLinkRuntime({ rx_bps: 999 }) } }),
    );
    expect(linkOnly).not.toBe(existing);
    expect(linkOnly.devices).toBe(existing.devices);
  });
});

describe('mergeRuntimeDeltaPatch', () => {
  it('preserves snapshot and record references for no-op runtime patches', () => {
    const existing = makeSnapshot({
      devices: {
        'dev-1': makeDeviceRuntime({
          cpu_percent: 50,
          mem_percent: 25,
        }),
      },
      links: {
        'link-1': makeLinkRuntime({
          tx_bps: 100,
          rx_bps: 200,
        }),
      },
    });

    const result = mergeRuntimeDeltaPatch(existing, {
      devices: {
        'dev-1': {
          device_id: 'dev-1',
          cpu_percent: 50,
          runtime_flags: [],
          field_states: { ...existing.devices['dev-1'].field_states },
        },
      },
      links: {
        'link-1': {
          link_id: 'link-1',
          rx_bps: 200,
        },
      },
    });

    expect(result).toBe(existing);
    expect(result.devices['dev-1']).toBe(existing.devices['dev-1']);
    expect(result.links['link-1']).toBe(existing.links['link-1']);
  });

  it('merges partial device and link patches without dropping existing runtime fields', () => {
    const existing = makeSnapshot({
      devices: {
        'dev-1': makeDeviceRuntime({
          cpu_percent: 50,
          mem_percent: 25,
        }),
      },
      links: {
        'link-1': makeLinkRuntime({
          tx_bps: 100,
          rx_bps: 200,
        }),
      },
    });

    const result = mergeRuntimeDeltaPatch(existing, {
      devices: {
        'dev-1': {
          device_id: 'dev-1',
          cpu_percent: null,
        },
      },
      links: {
        'link-1': {
          link_id: 'link-1',
          rx_bps: 250,
        },
      },
    });

    expect(result.devices['dev-1']).toEqual({
      ...existing.devices['dev-1'],
      cpu_percent: null,
    });
    expect(result.devices['dev-1'].mem_percent).toBe(25);
    expect(result.links['link-1']).toEqual({
      ...existing.links['link-1'],
      rx_bps: 250,
    });
    expect(result.links['link-1'].tx_bps).toBe(100);
  });
});

describe('parseDeviceRuntime', () => {
  it('preserves explicit null runtime values and approved reason enums', () => {
    const runtime = parseDeviceRuntime({
      device_id: 'dev-1',
      operational_status: 'probing',
      primary_health: 'probing',
      runtime_flags: ['background_pending'],
      field_states: { uptime: 'missing', cpu: 'missing', memory: 'missing' },
      network_reachable: 'unknown',
      snmp_reachable: 'unknown',
      reachability: 'soft_down',
      health: 'warning',
      freshness: 'awaiting_poll',
      primary_reason: 'awaiting_poll',
      metrics_status: 'unavailable',
      metrics_reason: 'upstream_unavailable',
      alert_status: 'degraded',
      firing_alert_count: 2,
      last_collected_at: null,
      last_polled_at: null,
      expected_poll_interval_seconds: null,
      cpu_percent: null,
      mem_percent: null,
      temp_celsius: null,
      uptime_secs: null,
    });

    expect(runtime.freshness).toBe('awaiting_poll');
    expect(runtime.primary_reason).toBe('awaiting_poll');
    expect(runtime.metrics_reason).toBe('upstream_unavailable');
    expect(runtime.last_collected_at).toBeNull();
    expect(runtime.cpu_percent).toBeNull();
  });

  it('rejects device runtime records with invalid required semantic fields', () => {
    expect(() =>
      parseDeviceRuntime({
        device_id: 'dev-1',
        operational_status: 'invalid-status',
        reachability: 'up',
        health: 'healthy',
        freshness: 'fresh',
        primary_reason: 'ok',
        metrics_status: 'available',
        metrics_reason: 'ok',
        alert_status: 'normal',
        firing_alert_count: 0,
        last_collected_at: null,
        last_polled_at: null,
        expected_poll_interval_seconds: null,
        cpu_percent: null,
        mem_percent: null,
        temp_celsius: null,
        uptime_secs: null,
      }),
    ).toThrow('invalid device runtime payload');
  });

  it('rejects device runtime records when required nullable runtime fields are missing or invalid', () => {
    expect(() =>
      parseDeviceRuntime({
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
        last_polled_at: null,
        expected_poll_interval_seconds: null,
        cpu_percent: null,
        mem_percent: null,
        temp_celsius: null,
        uptime_secs: null,
      }),
    ).toThrow('invalid device runtime payload');

    expect(() =>
      parseDeviceRuntime({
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
        last_collected_at: null,
        last_polled_at: null,
        expected_poll_interval_seconds: '60',
        cpu_percent: null,
        mem_percent: null,
        temp_celsius: null,
        uptime_secs: null,
      }),
    ).toThrow('invalid device runtime payload');
  });
});

describe('parseLinkRuntime', () => {
  it('rejects link runtime records with invalid required semantic fields', () => {
    expect(() =>
      parseLinkRuntime({
        link_id: 'link-1',
        source_device_id: 'dev-1',
        target_device_id: 'dev-2',
        source_if_name: 'ether1',
        target_if_name: 'ether2',
        metrics_status: 'unmonitored',
        metrics_reason: 'unmonitored',
        last_collected_at: null,
        tx_bps: null,
        rx_bps: null,
        utilization: null,
      }),
    ).toThrow('invalid link runtime payload');
  });

  it('rejects link runtime records when required nullable telemetry fields are missing or invalid', () => {
    expect(() =>
      parseLinkRuntime({
        link_id: 'link-1',
        source_device_id: 'dev-1',
        target_device_id: 'dev-2',
        source_if_name: 'ether1',
        target_if_name: 'ether2',
        metrics_status: 'available',
        metrics_reason: 'ok',
        tx_bps: null,
        rx_bps: null,
        utilization: null,
      }),
    ).toThrow('invalid link runtime payload');

    expect(() =>
      parseLinkRuntime({
        link_id: 'link-1',
        source_device_id: 'dev-1',
        target_device_id: 'dev-2',
        source_if_name: 'ether1',
        target_if_name: 'ether2',
        metrics_status: 'available',
        metrics_reason: 'ok',
        last_collected_at: null,
        tx_bps: '1000',
        rx_bps: null,
        utilization: null,
      }),
    ).toThrow('invalid link runtime payload');
  });
});

describe('parseSnapshotPayload', () => {
  it('does not synthesize removed split-map sections', () => {
    const message = parseWSMessage({
      type: 'snapshot',
      payload: {
        version: 7,
        snapshot: {
          devices: {},
          links: {},
        },
      },
    });

    const payload = (message as { type: 'snapshot'; payload: SnapshotEnvelopePayload }).payload;
    expect((payload.snapshot as Record<string, unknown>).device_metrics).toBeUndefined();
    expect((payload.snapshot as Record<string, unknown>).link_metrics).toBeUndefined();
    expect((payload.snapshot as Record<string, unknown>).device_statuses).toBeUndefined();
  });

  it('fails snapshot parsing when normalized sections are missing', () => {
    expect(() =>
      parseWSMessage({
        type: 'snapshot',
        payload: {
          devices: {},
        },
      }),
    ).toThrow('invalid snapshot payload');

    expect(() =>
      parseWSMessage({
        type: 'snapshot_delta',
        payload: {
          delta: {
            links: {},
          },
        },
      }),
    ).toThrow('invalid snapshot payload');
  });

  it('fails snapshot parsing when a normalized device runtime record is malformed', () => {
    expect(() =>
      parseWSMessage({
        type: 'snapshot',
        payload: {
          devices: {
            'dev-1': {
              ...makeDeviceRuntime(),
              operational_status: 'broken',
            },
            'dev-2': makeDeviceRuntime({ device_id: 'dev-2' }),
          },
          links: {},
        },
      }),
    ).toThrow('invalid device runtime payload');
  });

  it('fails snapshot parsing when device map keys do not match device_id', () => {
    expect(() =>
      parseWSMessage({
        type: 'snapshot',
        payload: {
          devices: {
            'dev-1': makeDeviceRuntime({ device_id: 'dev-2' }),
          },
          links: {},
        },
      }),
    ).toThrow('invalid snapshot payload');
  });

  it('fails snapshot parsing when a normalized link runtime record is malformed', () => {
    expect(() =>
      parseWSMessage({
        type: 'snapshot',
        payload: {
          devices: {},
          links: {
            'link-1': {
              ...makeLinkRuntime(),
              metrics_status: 'broken',
            },
            'link-2': makeLinkRuntime({
              link_id: 'link-2',
              source_device_id: 'dev-2',
              target_device_id: 'dev-3',
            }),
          },
        },
      }),
    ).toThrow('invalid link runtime payload');
  });

  it('accepts normalized link runtime records when interface names are present but empty', () => {
    const message = parseWSMessage({
      type: 'snapshot_delta',
      payload: {
        delta: {
          devices: {},
          links: {
            'link-1': makeLinkRuntime({
              source_if_name: '',
              target_if_name: '',
              metrics_status: 'unavailable',
              metrics_reason: 'no_data',
              last_collected_at: null,
              tx_bps: null,
              rx_bps: null,
              utilization: null,
            }),
          },
        },
      },
    });

    expect(message.type).toBe('snapshot_delta');
    expect(
      (
        message as {
          type: 'snapshot_delta';
          payload: { delta: { links: Record<string, LinkRuntimeDTO> } };
        }
      ).payload.delta.links['link-1'].source_if_name,
    ).toBe('');
    expect(
      (
        message as {
          type: 'snapshot_delta';
          payload: { delta: { links: Record<string, LinkRuntimeDTO> } };
        }
      ).payload.delta.links['link-1'].target_if_name,
    ).toBe('');
  });

  it('parses versioned topology_changed invalidation payloads', () => {
    const message = parseWSMessage({
      type: 'topology_changed',
      payload: {
        topology_version: 12,
        reason: 'topology_dirty',
        recommended_endpoint: '/api/v1/topology/canvas',
      },
    });

    expect(message).toEqual({
      type: 'topology_changed',
      payload: {
        topology_version: 12,
        reason: 'topology_dirty',
        recommended_endpoint: '/api/v1/topology/canvas',
      },
    });
  });

  it('parses map-scoped device import topology progress invalidations', () => {
    const message = parseWSMessage({
      type: 'device_import_topology_run_changed',
      payload: { run_id: 'run-1', map_id: 'map-1' },
    });

    expect(message).toEqual({
      type: 'device_import_topology_run_changed',
      payload: { run_id: 'run-1', map_id: 'map-1' },
    });
  });

  it('fails snapshot parsing when link map keys do not match link_id', () => {
    expect(() =>
      parseWSMessage({
        type: 'snapshot_delta',
        payload: {
          delta: {
            devices: {},
            links: {
              'link-1': makeLinkRuntime({ link_id: 'link-2' }),
            },
          },
        },
      }),
    ).toThrow('invalid snapshot payload');
  });
});

describe('alertStatusForDevice and buildAlertStatusByDeviceMap', () => {
  const sampleAlerts: AlertDTO[] = [
    {
      device_id: 'dev-warning',
      severity: 'warning',
      alert_name: 'CpuHigh',
      state: 'firing',
      summary: 'cpu high',
    },
    {
      device_id: 'dev-critical-first',
      severity: 'critical',
      alert_name: 'DeviceDown',
      state: 'firing',
      summary: 'down',
    },
    {
      device_id: 'dev-critical-first',
      severity: 'warning',
      alert_name: 'CpuHigh',
      state: 'firing',
      summary: 'cpu high',
    },
    {
      device_id: 'dev-critical-second',
      severity: 'warning',
      alert_name: 'CpuHigh',
      state: 'firing',
      summary: 'cpu high',
    },
    {
      device_id: 'dev-critical-second',
      severity: 'critical',
      alert_name: 'DeviceDown',
      state: 'firing',
      summary: 'down',
    },
    {
      device_id: 'dev-resolved',
      severity: 'critical',
      alert_name: 'DeviceDown',
      state: 'resolved',
      summary: 'recovered',
    },
    {
      device_id: 'dev-info',
      severity: 'info',
      alert_name: 'Notice',
      state: 'firing',
      summary: 'info only',
    },
  ];

  it('derives device alert status in a single pass with critical overriding warning', () => {
    expect(alertStatusForDevice('dev-warning', sampleAlerts)).toBe('degraded');
    expect(alertStatusForDevice('dev-critical-first', sampleAlerts)).toBe('down');
    expect(alertStatusForDevice('dev-critical-second', sampleAlerts)).toBe('down');
    expect(alertStatusForDevice('dev-resolved', sampleAlerts)).toBe('normal');
    expect(alertStatusForDevice('dev-info', sampleAlerts)).toBe('normal');
    expect(alertStatusForDevice('dev-missing', sampleAlerts)).toBe('normal');
  });

  it('indexes active firing alert severities into a per-device map in one pass', () => {
    const statusByDevice = buildAlertStatusByDeviceMap(sampleAlerts);

    expect(statusByDevice.get('dev-warning')).toBe('degraded');
    expect(statusByDevice.get('dev-critical-first')).toBe('down');
    expect(statusByDevice.get('dev-critical-second')).toBe('down');
    expect(statusByDevice.get('dev-resolved')).toBeUndefined();
    expect(statusByDevice.get('dev-info')).toBeUndefined();
    expect(statusByDevice.size).toBe(3);
  });
});
