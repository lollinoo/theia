/**
 * Provides frontend API helpers for client endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */

export * from './admin';
export * from './areas';
export * from './auth';
export * from './backup';
export * from './canvas';
export * from './credentials';
export * from './device';
export * from './deviceImport';
export {
  ApiHttpError,
  RestoreEncryptionKeyRequiredError,
  ServerError,
  ValidationError,
} from './errors';
export * from './grafana';
export * from './instanceBackup';
export * from './monitoringAlerts';
export * from './monitoringDashboards';
export * from './monitoringDatasources';
export * from './monitoringLogs';
export * from './runtime';
export * from './settings';
export * from './snmp';
export { headersWithCsrf } from './transport';
export * from './vendor';
