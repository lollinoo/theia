/**
 * Provides frontend API helpers for vendor endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import { type VendorConfig } from '../types/api';
import { finiteNumberField, recordField, stringArray, stringField } from './parsers';
import { requestJSON, requestJSONWithBody } from './transport';

function parseVendorConfigBody(
  value: unknown,
  fallbackName: string,
  fallbackDisplayName: string,
): VendorConfig['config'] {
  const cfg = recordField(value) ?? {};
  const vendorMeta = recordField(cfg.vendor) ?? {};
  const detection = recordField(cfg.detection) ?? {};
  const metrics = recordField(cfg.metrics) ?? {};
  const prometheus = recordField(metrics.prometheus) ?? {};
  const snmp = recordField(cfg.snmp) ?? {};
  const backup = recordField(cfg.backup) ?? {};
  const sshCommands = recordField(backup.ssh_commands) ?? {};
  const binaryBackup = recordField(sshCommands.binary_backup);

  return {
    ...cfg,
    vendor: {
      ...vendorMeta,
      name: stringField(vendorMeta, 'name') || fallbackName,
      display_name: stringField(vendorMeta, 'display_name') || fallbackDisplayName,
    },
    detection: {
      ...detection,
      sys_object_id_prefixes: stringArray(detection.sys_object_id_prefixes),
      sys_descr_patterns: stringArray(detection.sys_descr_patterns),
    },
    metrics: {
      ...metrics,
      prometheus: {
        ...prometheus,
        cpu: stringField(prometheus, 'cpu'),
        memory: stringField(prometheus, 'memory'),
        temperature: stringField(prometheus, 'temperature'),
        uptime: stringField(prometheus, 'uptime'),
      },
    },
    snmp: {
      ...snmp,
      temperature_oid: stringField(snmp, 'temperature_oid'),
      temperature_scale: finiteNumberField(snmp, 'temperature_scale'),
      cpu_oid: stringField(snmp, 'cpu_oid'),
      memory_used_oid: stringField(snmp, 'memory_used_oid'),
      memory_total_oid: stringField(snmp, 'memory_total_oid'),
    },
    backup: {
      ...backup,
      supported: backup.supported === true,
      methods: stringArray(backup.methods),
      default_method: stringField(backup, 'default_method'),
      ssh_commands: (() => {
        const { binary_backup: _rawBinaryBackup, ...restSshCommands } = sshCommands;
        return {
          ...restSshCommands,
          export_running: stringField(sshCommands, 'export_running'),
          export_compact: stringField(sshCommands, 'export_compact'),
          export_verbose: stringField(sshCommands, 'export_verbose'),
          export_startup: stringField(sshCommands, 'export_startup'),
          ...(binaryBackup
            ? {
                binary_backup: {
                  save_command: stringField(binaryBackup, 'save_command'),
                  remote_file_path: stringField(binaryBackup, 'remote_file_path'),
                  cleanup_command: stringField(binaryBackup, 'cleanup_command'),
                },
              }
            : {}),
        };
      })(),
    },
  };
}

function parseVendorConfigRecord(value: unknown): VendorConfig {
  const rec = recordField(value) ?? {};
  const name = stringField(rec, 'name');
  const displayName = stringField(rec, 'display_name');
  return {
    name,
    display_name: displayName,
    config: parseVendorConfigBody(rec.config, name, displayName),
  };
}

// fetchVendorConfig loads one vendor configuration record by vendor name.
export async function fetchVendorConfig(name: string, signal?: AbortSignal): Promise<VendorConfig> {
  const payload = await requestJSON(`/api/v1/vendors/${encodeURIComponent(name)}`, { signal });
  return parseVendorConfigRecord(recordField(payload)?.data);
}

// updateVendorConfig saves one vendor configuration and returns the normalized record.
export async function updateVendorConfig(
  name: string,
  config: VendorConfig['config'],
  signal?: AbortSignal,
): Promise<VendorConfig> {
  const response = await requestJSONWithBody(
    `/api/v1/vendors/${encodeURIComponent(name)}`,
    'PUT',
    config,
    { signal },
  );
  return parseVendorConfigRecord(recordField(response)?.data);
}
