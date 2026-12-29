/**
 * Shared SNMP v2c/v3 credential fields primitive used across device add and device config panels.
 * Keeps SNMP protocol options, profile selection, and field validation consistent.
 */
import type { SNMPProfile } from '../../types/api';
import { MAX_STRING_LENGTH, validateMaxLength } from '../../utils/validation';
import type { DeviceFormModel } from './deviceFormModels';

const AUTH_PROTOCOL_OPTIONS = ['SHA', 'MD5', 'SHA-224', 'SHA-256', 'SHA-384', 'SHA-512'] as const;
const PRIV_PROTOCOL_OPTIONS = ['AES', 'DES'] as const;

interface SnmpCredentialsFieldsProps {
  variant: 'create' | 'edit';
  snmp: DeviceFormModel['snmp'];
  profiles: SNMPProfile[];
  fieldErrors: Record<string, string>;
  disabled?: boolean;
  onSnmpChange: (update: Partial<DeviceFormModel['snmp']>) => void;
  onFieldError: (field: string, err: string | null) => void;
  onProfileSelected: (profileId: string) => void;
}

const SELECT_CLASS =
  'w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60';

const BASE_INPUT_CLASS =
  'w-full rounded-lg border bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60';

/** Renders the shared SnmpCredentialsFields primitive for SNMP v2c/v3 configuration. */
export function SnmpCredentialsFields({
  variant,
  snmp,
  profiles,
  fieldErrors,
  disabled = false,
  onSnmpChange,
  onFieldError,
  onProfileSelected,
}: SnmpCredentialsFieldsProps) {
  const isCreate = variant === 'create';
  const isV3 = snmp.version === '3';
  const needsAuth = snmp.securityLevel === 'authNoPriv' || snmp.securityLevel === 'authPriv';
  const needsPriv = snmp.securityLevel === 'authPriv';

  function handleVersionChange(nextVersion: DeviceFormModel['snmp']['version']) {
    if (nextVersion === '3') {
      const nextUpdate: Partial<DeviceFormModel['snmp']> = { version: '3' };
      if (needsAuth && !snmp.authProtocol) {
        nextUpdate.authProtocol = 'SHA';
      }
      if (needsPriv && !snmp.privProtocol) {
        nextUpdate.privProtocol = 'AES';
      }
      onSnmpChange(nextUpdate);
      return;
    }
    onSnmpChange({ version: '2c' });
  }

  function handleSecurityLevelChange(nextLevel: string) {
    const nextUpdate: Partial<DeviceFormModel['snmp']> = { securityLevel: nextLevel };
    if ((nextLevel === 'authNoPriv' || nextLevel === 'authPriv') && !snmp.authProtocol) {
      nextUpdate.authProtocol = 'SHA';
    }
    if (nextLevel === 'authPriv' && !snmp.privProtocol) {
      nextUpdate.privProtocol = 'AES';
    }
    onSnmpChange(nextUpdate);
  }

  function handleCommunityBlur() {
    onFieldError(
      'community',
      validateMaxLength(snmp.community, MAX_STRING_LENGTH, 'Community string'),
    );
  }

  function handleUsernameBlur() {
    onFieldError('username', validateMaxLength(snmp.username, MAX_STRING_LENGTH, 'Username'));
  }

  const profileSelect =
    profiles.length > 0 ? (
      <select
        defaultValue=""
        disabled={disabled}
        onChange={(e) => {
          if (e.target.value) {
            onProfileSelected(e.target.value);
            e.target.value = '';
          }
        }}
        className={SELECT_CLASS}
      >
        <option value="" disabled>
          {isCreate ? 'Select a credential profile...' : 'Load credentials from profile...'}
        </option>
        {profiles.map((profile) => (
          <option key={profile.id} value={profile.id}>
            {profile.name} (SNMP {profile.snmp.version})
          </option>
        ))}
      </select>
    ) : null;

  const versionSelect = (
    <select
      value={snmp.version}
      disabled={disabled}
      onChange={(e) => handleVersionChange(e.target.value as DeviceFormModel['snmp']['version'])}
      className={SELECT_CLASS}
    >
      <option value="2c">{isCreate ? 'v2c' : 'SNMP v2c'}</option>
      <option value="3">{isCreate ? 'v3' : 'SNMP v3'}</option>
    </select>
  );

  const communityInput = (
    <>
      <input
        type="text"
        value={snmp.community}
        disabled={disabled}
        onChange={(e) => {
          onSnmpChange({ community: e.target.value });
          onFieldError('community', null);
        }}
        onBlur={handleCommunityBlur}
        placeholder={isCreate ? 'public' : 'SNMP Community (leave blank to keep current)'}
        className={`${BASE_INPUT_CLASS}${fieldErrors['community'] ? ' border-status-down' : ' border-outline-subtle'}`}
      />
      {fieldErrors['community'] && (
        <p className="mt-1 text-xs text-status-down">{fieldErrors['community']}</p>
      )}
    </>
  );

  const usernameInput = (
    <>
      <input
        type="text"
        value={snmp.username}
        disabled={disabled}
        onChange={(e) => {
          onSnmpChange({ username: e.target.value });
          onFieldError('username', null);
        }}
        onBlur={handleUsernameBlur}
        placeholder={isCreate ? 'snmpv3user' : 'Username'}
        className={`${BASE_INPUT_CLASS}${fieldErrors['username'] ? ' border-status-down' : ' border-outline-subtle'}`}
      />
      {fieldErrors['username'] && (
        <p className="mt-1 text-xs text-status-down">{fieldErrors['username']}</p>
      )}
    </>
  );

  const securityLevelSelect = (
    <select
      value={snmp.securityLevel}
      disabled={disabled}
      onChange={(e) => handleSecurityLevelChange(e.target.value)}
      className={SELECT_CLASS}
    >
      <option value="noAuthNoPriv">No Auth, No Privacy</option>
      <option value="authNoPriv">Auth, No Privacy</option>
      <option value="authPriv">Auth + Privacy</option>
    </select>
  );

  const authProtocolSelect = (
    <select
      value={snmp.authProtocol || 'SHA'}
      disabled={disabled}
      onChange={(e) => onSnmpChange({ authProtocol: e.target.value })}
      className={SELECT_CLASS}
    >
      {AUTH_PROTOCOL_OPTIONS.map((protocol) => (
        <option key={protocol} value={protocol}>
          {protocol}
        </option>
      ))}
    </select>
  );

  const authPasswordInput = (
    <input
      type="password"
      value={snmp.authPassword}
      disabled={disabled}
      onChange={(e) => onSnmpChange({ authPassword: e.target.value })}
      placeholder={isCreate ? 'Authentication passphrase' : 'Auth Key'}
      autoComplete="new-password"
      className={`${BASE_INPUT_CLASS} border-outline-subtle`}
    />
  );

  const privProtocolSelect = (
    <select
      value={snmp.privProtocol || 'AES'}
      disabled={disabled}
      onChange={(e) => onSnmpChange({ privProtocol: e.target.value })}
      className={SELECT_CLASS}
    >
      {PRIV_PROTOCOL_OPTIONS.map((protocol) => (
        <option key={protocol} value={protocol}>
          {protocol}
        </option>
      ))}
    </select>
  );

  const privPasswordInput = (
    <input
      type="password"
      value={snmp.privPassword}
      disabled={disabled}
      onChange={(e) => onSnmpChange({ privPassword: e.target.value })}
      placeholder={isCreate ? 'Privacy passphrase' : 'Encryption Key'}
      autoComplete="new-password"
      className={`${BASE_INPUT_CLASS} border-outline-subtle`}
    />
  );

  if (isCreate) {
    return (
      <div className="space-y-3 bg-surface-high rounded-lg p-3">
        <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
          SNMP Credentials
        </p>

        {profileSelect && (
          <div className="space-y-1">
            <label className="text-xs text-on-bg-secondary">Load from Profile</label>
            {profileSelect}
          </div>
        )}

        <div className="space-y-1">
          <label className="text-xs text-on-bg-secondary">Version</label>
          {versionSelect}
        </div>

        {!isV3 && (
          <div className="space-y-1">
            <label className="text-xs text-on-bg-secondary">Community</label>
            {communityInput}
          </div>
        )}

        {isV3 && (
          <div className="space-y-2">
            <div className="space-y-1">
              <label className="text-xs text-on-bg-secondary">Username</label>
              {usernameInput}
            </div>

            <div className="space-y-1">
              <label className="text-xs text-on-bg-secondary">Security Level</label>
              {securityLevelSelect}
            </div>

            {needsAuth && (
              <>
                <div className="space-y-1">
                  <label className="text-xs text-on-bg-secondary">Auth Protocol</label>
                  {authProtocolSelect}
                </div>
                <div className="space-y-1">
                  <label className="text-xs text-on-bg-secondary">Auth Key</label>
                  {authPasswordInput}
                </div>
              </>
            )}

            {needsPriv && (
              <>
                <div className="space-y-1">
                  <label className="text-xs text-on-bg-secondary">Encryption Protocol</label>
                  {privProtocolSelect}
                </div>
                <div className="space-y-1">
                  <label className="text-xs text-on-bg-secondary">Encryption Key</label>
                  {privPasswordInput}
                </div>
              </>
            )}
          </div>
        )}
      </div>
    );
  }

  return (
    <>
      {profileSelect}
      {versionSelect}
      {!isV3 && communityInput}
      {isV3 && (
        <div className="space-y-2 bg-surface-high rounded-lg p-3">
          <p className="text-xs text-on-bg-secondary">
            SNMPv3 Credentials (leave blank to keep current)
          </p>
          {usernameInput}
          {securityLevelSelect}
          {needsAuth && (
            <>
              {authProtocolSelect}
              {authPasswordInput}
            </>
          )}
          {needsPriv && (
            <>
              {privProtocolSelect}
              {privPasswordInput}
            </>
          )}
        </div>
      )}
    </>
  );
}
