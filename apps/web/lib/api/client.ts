/**
 * Browser-side client for the Go API. The browser never calls the ADK
 * runtime directly; chat streaming also goes through Go.
 *
 * ponytail: response types stay `unknown` until packages/contracts/openapi
 * has real schemas. Generate types from OpenAPI instead of hand-writing
 * contract shapes here.
 */

const configuredBase = process.env.NEXT_PUBLIC_API_BASE_URL?.trim();
// Unset or empty falls back to same-origin. Local development must set the Go
// API origin explicitly; a production build must never silently call localhost.
export const apiBaseUrl = (configuredBase ?? "").replace(/\/+$/, "");

export function apiUrl(path: string): string {
  return `${apiBaseUrl}/api/v1${path}`;
}

let apiTokenPromise: Promise<string | null> | null = null;

/**
 * Development bearer token used by the Go API. In the browser it is fetched
 * from a dev-only Next route and kept in memory, never in storage. Production
 * builds have no token and the route returns 404.
 */
export async function getApiToken(): Promise<string | null> {
  if (typeof window === "undefined") {
    return process.env.ALULUM_API_DEV_TOKEN?.trim() || null;
  }

  apiTokenPromise ??= fetch("/api/dev-token", { cache: "no-store" })
    .then(async (response) => {
      if (!response.ok) return null;
      const body = (await response.json()) as { token?: string };
      return body.token?.trim() || null;
    })
    .catch(() => {
      apiTokenPromise = null;
      return null;
    });

  return apiTokenPromise;
}

type ApiErrorBody = {
  error?: { code?: string; message?: string; request_id?: string };
};

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly requestId?: string;

  constructor(
    message: string,
    status: number,
    code: string = "UNKNOWN",
    requestId?: string,
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.requestId = requestId;
  }
}

export async function apiFetch<T>(
  path: string,
  init: RequestInit = {},
): Promise<T> {
  const headers = new Headers(init.headers);
  if (!headers.has("Accept")) headers.set("Accept", "application/json");
  if (init.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const token = await getApiToken();
  if (token && !headers.has("Authorization")) {
    headers.set("Authorization", `Bearer ${token}`);
  }

  const response = await fetch(apiUrl(path), {
    ...init,
    headers,
    // Bearer auth only. The Go CORS policy does not allow credentialed
    // cross-origin requests.
    credentials: init.credentials ?? "same-origin",
  });

  if (!response.ok) {
    let body: ApiErrorBody | undefined;
    try {
      body = (await response.json()) as ApiErrorBody;
    } catch {
      // Non-JSON error response; fall back to the status code.
    }
    throw new ApiError(
      body?.error?.message ?? `Permintaan gagal (${response.status})`,
      response.status,
      body?.error?.code,
      body?.error?.request_id,
    );
  }

  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}
