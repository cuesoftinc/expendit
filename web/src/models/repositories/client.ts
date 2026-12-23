/**
 * API client — the single network access point for repositories (MVC:
 * models are the only layer that talks to the network). Targets the in-app
 * mock server in TEST_MODE, /api/v1 otherwise; parses the ecosystem error
 * envelope {"error": {code, message, details}} into ApiError.
 */

import { getAuthProvider } from "@/auth";
import { redirectExpiredSession } from "@/lib/auth/session-redirect";
import { env } from "@/config/env";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details: Record<string, unknown>;
  readonly retryAfter: string | null;

  constructor(
    status: number,
    code: string,
    message: string,
    details: Record<string, unknown> = {},
    retryAfter: string | null = null,
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.details = details;
    this.retryAfter = retryAfter;
  }
}

export interface RequestOptions {
  /** Org context header (api.md §5); absent = personal org. */
  orgId?: string;
  /** Idempotency key for upload/purge/report creation (api.md §4). */
  idempotencyKey?: string;
  /** Extra headers, e.g. Upload-Ticket on POST /uploads (system-design.md §6.1). */
  headers?: Record<string, string>;
  query?: Record<string, string | number | boolean | undefined>;
  signal?: AbortSignal;
}

const buildUrl = (path: string, query?: RequestOptions["query"]): string => {
  const url = `${env.apiBase}${path}`;
  if (!query) return url;
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined) params.set(key, String(value));
  }
  const qs = params.toString();
  return qs ? `${url}?${qs}` : url;
};

/** TEST_MODE bearer only; the real session travels as an HttpOnly cookie. */
const bearerToken = async (): Promise<string | null> => {
  try {
    return await getAuthProvider().getBearerToken();
  } catch {
    return null;
  }
};

const request = async <T>(
  method: string,
  path: string,
  body?: unknown,
  options: RequestOptions = {},
): Promise<T> => {
  const headers: Record<string, string> = { ...options.headers };
  // The upload gateway authenticates by ticket only (S-5): requests that
  // carry an Upload-Ticket get no session or org header.
  if (!headers["Upload-Ticket"]) {
    const token = await bearerToken();
    if (token) headers.Authorization = `Bearer ${token}`;
    if (options.orgId) headers["X-Org-Id"] = options.orgId;
  }
  if (options.idempotencyKey)
    headers["Idempotency-Key"] = options.idempotencyKey;

  let payload: BodyInit | undefined;
  if (body instanceof FormData) {
    payload = body;
  } else if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  }

  const response = await fetch(buildUrl(path, options.query), {
    method,
    headers,
    body: payload,
    signal: options.signal,
    credentials: "include",
  });

  if (
    response.status === 401 &&
    !env.testMode &&
    !path.startsWith("/auth/") &&
    !headers["Upload-Ticket"]
  ) {
    // A 401 on the restore read is an ordinary signed-out visitor
    // (flows/auth.md §2): the route guards own that navigation.
    if (path === "/me") getAuthProvider().clearSession();
    else redirectExpiredSession();
  }

  if (response.status === 204) return undefined as T;

  const isJson = response.headers
    .get("content-type")
    ?.includes("application/json");
  const data = isJson ? await response.json() : null;

  if (!response.ok) {
    const envelope = (data ?? {}) as {
      error?: { code?: string; message?: string; details?: object };
    };
    throw new ApiError(
      response.status,
      envelope.error?.code ?? "unknown_error",
      envelope.error?.message ?? response.statusText,
      (envelope.error?.details as Record<string, unknown>) ?? {},
      response.headers.get("Retry-After"),
    );
  }

  return data as T;
};

export const api = {
  get: <T>(path: string, options?: RequestOptions) =>
    request<T>("GET", path, undefined, options),
  post: <T>(path: string, body?: unknown, options?: RequestOptions) =>
    request<T>("POST", path, body, options),
  put: <T>(path: string, body?: unknown, options?: RequestOptions) =>
    request<T>("PUT", path, body, options),
  patch: <T>(path: string, body?: unknown, options?: RequestOptions) =>
    request<T>("PATCH", path, body, options),
  delete: <T>(path: string, options?: RequestOptions) =>
    request<T>("DELETE", path, undefined, options),
};
