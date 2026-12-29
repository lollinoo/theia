/**
 * Provides frontend API helpers for errors endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
/**
 * Thrown by the API client when the backend returns a 400 Bad Request response.
 * The message contains the user-facing validation error from the backend.
 */
export class ValidationError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'ValidationError';
  }
}

/** Thrown when a restore archive requires an encryption key that is missing or mismatched. */
export class RestoreEncryptionKeyRequiredError extends ValidationError {
  public readonly missingKeyIds: string[];

  constructor(message: string, missingKeyIds: string[] = []) {
    super(message);
    this.name = 'RestoreEncryptionKeyRequiredError';
    this.missingKeyIds = missingKeyIds;
  }
}

/** Indicates that a confirmed restore may have been accepted before its connection was interrupted. */
export class RestoreOutcomeUnknownError extends Error {
  constructor() {
    super('Restore outcome is being verified');
    this.name = 'RestoreOutcomeUnknownError';
  }
}

/**
 * Thrown by the API client when the backend returns a non-OK HTTP response
 * that is not mapped to ValidationError or ServerError.
 */
export class ApiHttpError extends Error {
  public readonly status: number;
  public readonly path: string;

  constructor(status: number, path: string, message: string) {
    super(message);
    this.name = 'ApiHttpError';
    this.status = status;
    this.path = path;
  }
}

/**
 * Thrown by the API client when the backend returns a 500 Internal Server Error.
 * Contains an optional correlation ID for log lookup — displayed to the user as
 * "Something went wrong (ref: <correlationId>)" when present.
 */
export class ServerError extends Error {
  public readonly correlationId: string | undefined;

  constructor(message: string, correlationId: string | undefined) {
    super(message);
    this.name = 'ServerError';
    this.correlationId = correlationId;
  }
}
