/**
 * Provides frontend API helpers for credentials endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import {
  type CredentialProfile,
  parseCredentialProfileResponse,
  parseCredentialProfilesResponse,
} from '../types/api';
import { requestJSON, requestJSONWithBody } from './transport';

// fetchCredentialProfiles loads saved credential profiles without revealing secrets.
export async function fetchCredentialProfiles(signal?: AbortSignal): Promise<CredentialProfile[]> {
  return parseCredentialProfilesResponse(
    await requestJSON('/api/v1/credential-profiles', { signal }),
  );
}

/** Describes the credential profile payload contract used by the frontend API boundary. */
export interface CredentialProfilePayload {
  name: string;
  description?: string;
  username: string;
  port: number;
  auth_method: string;
  secret: string;
  role: string;
}

// createCredentialProfile sends a new credential profile payload through the CSRF-aware transport.
export async function createCredentialProfile(
  payload: CredentialProfilePayload,
  signal?: AbortSignal,
): Promise<CredentialProfile> {
  return parseCredentialProfileResponse(
    await requestJSONWithBody('/api/v1/credential-profiles', 'POST', payload, { signal }),
  );
}

// updateCredentialProfile replaces one credential profile while keeping response parsing centralized.
export async function updateCredentialProfile(
  id: string,
  payload: CredentialProfilePayload,
  signal?: AbortSignal,
): Promise<CredentialProfile> {
  return parseCredentialProfileResponse(
    await requestJSONWithBody(
      `/api/v1/credential-profiles/${encodeURIComponent(id)}`,
      'PUT',
      payload,
      { signal },
    ),
  );
}

// deleteCredentialProfile removes one credential profile by ID.
export async function deleteCredentialProfile(id: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/credential-profiles/${encodeURIComponent(id)}`,
    'DELETE',
    undefined,
    { signal },
  );
}
