import { withWebBasePath } from "../runtimeConfig";

interface ApiErrorPayload {
  error_message?: string;
  error_code?: string;
  reason?: string;
  blocking_run_id?: string;
}

export class ApiError extends Error {
  readonly status: number;

  readonly code?: string;
  readonly reason?: string;
  readonly blockingRunID?: string;

  constructor(message: string, status: number, payload?: ApiErrorPayload) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = payload?.error_code;
    this.reason = payload?.reason;
    this.blockingRunID = payload?.blocking_run_id;
  }
}

async function readApiError(response: Response): Promise<ApiError> {
  try {
    const payload = (await response.json()) as ApiErrorPayload;
    return new ApiError(payload?.error_message || `HTTP ${response.status}`, response.status, payload);
  } catch {
    // Keep default fallback.
  }

  return new ApiError(`HTTP ${response.status}`, response.status);
}

export async function apiRequest<T>(path: string, init?: RequestInit, expectedStatus?: number): Promise<T> {
  const response = await fetch(withWebBasePath(path), init);
  if (!response.ok) {
    throw await readApiError(response);
  }

  if (expectedStatus !== undefined && response.status !== expectedStatus) {
    throw new ApiError(`HTTP ${response.status}`, response.status);
  }

  if (response.status === 204) {
    return undefined as T;
  }

  return (await response.json()) as T;
}

export async function apiTextRequest(path: string, init?: RequestInit): Promise<string> {
  const response = await fetch(withWebBasePath(path), init);
  if (!response.ok) {
    throw await readApiError(response);
  }

  return response.text();
}
