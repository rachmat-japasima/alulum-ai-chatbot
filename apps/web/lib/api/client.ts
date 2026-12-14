/**
 * Browser-side client for the Go API. The browser never calls the ADK
 * runtime directly; chat streaming also goes through Go.
 *
 * ponytail: response types stay `unknown` until packages/contracts/openapi
 * has real schemas. Generate types from OpenAPI instead of hand-writing
 * contract shapes here.
 */

export function apiUrl(path: string): string {
  return `/api/v1${path}`;
}

type ApiErrorBody = {
  error?: {
    code?: string;
    message?: string;
    request_id?: string;
    details?: unknown;
  };
};

export type ApiDetails = Record<string, unknown>;

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly requestId?: string;
  readonly details?: ApiDetails;
  readonly headers: Headers;

  constructor(
    message: string,
    status: number,
    code: string = "UNKNOWN",
    requestId?: string,
    details?: ApiDetails,
    headers: Headers = new Headers(),
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.requestId = requestId;
    this.details = details;
    this.headers = headers;
  }
}

export type ApiResult<T> = {
  data: T;
  response: Response;
};

export type DownloadResult = {
  blob: Blob;
  filename: string;
  response: Response;
};

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

async function readError(response: Response): Promise<ApiError> {
  let body: ApiErrorBody | undefined;
  try {
    body = (await response.json()) as ApiErrorBody;
  } catch {
    // Non-JSON error response; fall back to the status code.
  }
  const details = isRecord(body?.error?.details)
    ? (body.error.details as ApiDetails)
    : undefined;
  return new ApiError(
    body?.error?.message ?? `Permintaan gagal (${response.status})`,
    response.status,
    body?.error?.code ?? "UNKNOWN",
    body?.error?.request_id,
    details,
    response.headers,
  );
}

/**
 * Fetches one JSON API resource and keeps the response so callers can read
 * headers such as X-Idempotency-Replay.
 */
export async function apiRequest<T>(
  path: string,
  init: RequestInit = {},
): Promise<ApiResult<T>> {
  const headers = new Headers(init.headers);
  if (!headers.has("Accept")) headers.set("Accept", "application/json");
  // Fetch generates the multipart boundary itself. Never set a JSON body
  // type for FormData, and let the browser type other binary payloads.
  if (typeof init.body === "string" && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const response = await fetch(apiUrl(path), {
    ...init,
    headers,
    credentials: "same-origin",
  });

  if (!response.ok) throw await readError(response);

  if (response.status === 204) {
    return { data: undefined as T, response };
  }
  return { data: (await response.json()) as T, response };
}

export async function apiFetch<T>(
  path: string,
  init: RequestInit = {},
): Promise<T> {
  return (await apiRequest<T>(path, init)).data;
}

/** Fetches raw bytes and derives a safe attachment filename. */
export async function apiDownload(
  path: string,
  init: RequestInit = {},
): Promise<DownloadResult> {
  const headers = new Headers(init.headers);
  if (!headers.has("Accept")) headers.set("Accept", "application/octet-stream");
  const response = await fetch(apiUrl(path), {
    ...init,
    headers,
    credentials: "same-origin",
  });

  if (!response.ok) throw await readError(response);

  const filename = filenameFromContentDisposition(
    response.headers.get("content-disposition"),
  );
  return { blob: await response.blob(), filename, response };
}

const CONTROL_CHARACTERS = /[\u0000-\u001f\u007f]/gu;

/**
 * Reads `filename*` first (RFC 5987), then the quoted ASCII fallback. The
 * result is reduced to a basename and stripped of control characters.
 */
export function filenameFromContentDisposition(
  header: string | null,
  fallback = "unduhan",
): string {
  if (!header) return fallback;

  let name: string | undefined;
  const encoded = /filename\*\s*=\s*UTF-8''([^;]+)/iu.exec(header);
  if (encoded?.[1]) {
    try {
      name = decodeURIComponent(encoded[1].trim());
    } catch {
      name = encoded[1].trim();
    }
  }
  if (!name) {
    const quoted = /filename\s*=\s*"([^"]*)"/iu.exec(header);
    const bare = /filename\s*=\s*([^;]+)/iu.exec(header);
    name = quoted?.[1] ?? bare?.[1]?.trim();
  }

  const safe = (name ?? "")
    .replace(/^.*[\\/]/u, "")
    .replace(CONTROL_CHARACTERS, "")
    .trim();
  return safe || fallback;
}
