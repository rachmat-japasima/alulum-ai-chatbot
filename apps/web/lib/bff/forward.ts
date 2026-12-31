import {
  KNOWLEDGE_BFF_TIMEOUT_MS,
  bffRouteKind,
  isKnowledgeBodyCapped,
  isTrustedBFFMutation,
  isValidKnowledgeUploadAttempt,
  knowledgeLookupQueryError,
  isValidAdminIdempotencyKey,
  requiresAdminIdempotencyKey,
} from "./policy.ts";

const REQUEST_HEADERS = [
  "accept",
  "content-type",
  "idempotency-key",
  "knowledge-upload-attempt",
  "last-event-id",
  "x-request-id",
  "x-trace-id",
];

const RESPONSE_HEADERS = [
  "cache-control",
  "content-type",
  "content-disposition",
  "content-length",
  "x-content-type-options",
  "content-security-policy",
  "cross-origin-resource-policy",
  "x-request-id",
  "x-trace-id",
  "x-run-id",
  "x-run-status",
  "x-run-error-code",
  "x-conversation-id",
  "x-idempotency-replay",
  "x-vercel-ai-ui-message-stream",
  "connection",
  "x-accel-buffering",
];

const REQUEST_ID = /^[A-Za-z0-9._:-]{1,128}$/u;
const CONTENT_LENGTH = /^[0-9]+$/u;

type BFFSession = { user: { id: string } };

export type BFFDependencies = {
  getSession: (headers: Headers) => Promise<BFFSession | null>;
  getToken: (headers: Headers) => Promise<{ token: string } | null>;
  fetchImpl?: typeof fetch;
  timeoutMs?: number;
  expectedOrigin?: string;
  log?: (line: string) => void;
};

async function defaultDependencies(): Promise<BFFDependencies> {
  const { getServerAuth, getSessionFromHeaders } = await import(
    "@/lib/auth/server-auth"
  );
  return {
    getSession: (headers) => getSessionFromHeaders(headers),
    getToken: (headers) => getServerAuth().api.getToken({ headers }),
  };
}

function requestID(request: Request): string {
  const incoming = request.headers.get("x-request-id");
  return incoming && REQUEST_ID.test(incoming) ? incoming : crypto.randomUUID();
}

function jsonError(
  request: Request,
  status: number,
  code: string,
  message: string,
  details?: Record<string, unknown>,
): Response {
  const id = requestID(request);
  return Response.json(
    {
      error: {
        code,
        message,
        request_id: id,
        ...(details === undefined ? {} : { details }),
      },
    },
    {
      status,
      headers: { "cache-control": "no-store", "x-request-id": id },
    },
  );
}

function mediaType(value: string): string {
  return value.split(";")[0]?.trim().toLowerCase() ?? "";
}

function hasMultipartBoundary(value: string): boolean {
  if (mediaType(value) !== "multipart/form-data") return false;
  return /(?:^|;)\s*boundary=(?:"[^"]+"|[^;]+)/iu.test(value);
}

function requestHasBody(method: string): boolean {
  return method !== "GET" && method !== "HEAD";
}

/**
 * Wraps a request body so the approved byte cap holds even for unknown-length
 * streams. The over-limit chunk is never forwarded; the upstream request is
 * aborted and the caller receives REQUEST_TOO_LARGE.
 */
function cappedBody(
  body: ReadableStream<Uint8Array>,
  limit: number,
  onOverflow: () => void,
): ReadableStream<Uint8Array> {
  const reader = body.getReader();
  let consumed = 0;
  return new ReadableStream<Uint8Array>({
    async pull(controller) {
      const { done, value } = await reader.read();
      if (done) {
        controller.close();
        return;
      }
      consumed += value.byteLength;
      if (consumed > limit) {
        onOverflow();
        controller.error(new Error("BODY_TOO_LARGE"));
        return;
      }
      controller.enqueue(value);
    },
    cancel(reason) {
      return reader.cancel(reason);
    },
  });
}

export async function forwardToGo(request: Request): Promise<Response> {
  return forwardWithDependencies(request, await defaultDependencies());
}

export async function forwardWithDependencies(
  request: Request,
  dependencies: BFFDependencies,
): Promise<Response> {
  const requestURL = new URL(request.url);
  const kind = bffRouteKind(request.method, requestURL.pathname);
  if (kind === null) {
    return jsonError(request, 404, "NOT_FOUND", "The requested resource was not found.");
  }
  if (!isTrustedBFFMutation(request, dependencies.expectedOrigin)) {
    return jsonError(request, 403, "ORIGIN_FORBIDDEN", "The request origin is not allowed.");
  }

  const contentType = request.headers.get("content-type") ?? "";
  if (kind === "upload") {
    if (!hasMultipartBoundary(contentType)) {
      return jsonError(
        request,
        415,
        "UNSUPPORTED_MEDIA_TYPE",
        "The endpoint requires multipart form data.",
        { allowed_types: ["multipart/form-data"] },
      );
    }
    const attempt = request.headers.get("knowledge-upload-attempt");
    if (!isValidKnowledgeUploadAttempt(attempt)) {
      return jsonError(
        request,
        400,
        "INVALID_UPLOAD_ATTEMPT",
        "Upload attempts must be numbered 1 through 3.",
        { attempt: attempt ?? "", max_attempts: 3 },
      );
    }
  } else if (kind === "extraction") {
    if (mediaType(contentType) !== "application/json") {
      return jsonError(
        request,
        415,
        "UNSUPPORTED_MEDIA_TYPE",
        "The endpoint requires JSON or multipart form data.",
        { allowed_types: ["application/json"] },
      );
    }
  } else if (requestHasBody(request.method) && mediaType(contentType) !== "application/json") {
    return jsonError(request, 415, "UNSUPPORTED_MEDIA_TYPE", "JSON content is required.", {
      allowed_types: ["application/json"],
    });
  }

  if (requiresAdminIdempotencyKey(request.method, requestURL.pathname)) {
    const key = request.headers.get("idempotency-key");
    if (!isValidAdminIdempotencyKey(key)) {
      return jsonError(
        request,
        400,
        "INVALID_IDEMPOTENCY_KEY",
        "Idempotency-Key must match ^[A-Za-z0-9._-]{1,128}$.",
      );
    }
  }

  if (kind === "lookup") {
    const queryError = knowledgeLookupQueryError(requestURL.pathname, requestURL.searchParams);
    if (queryError) {
      return jsonError(
        request,
        400,
        queryError.code,
        queryError.message,
        queryError.details,
      );
    }
  }

  const cap = isKnowledgeBodyCapped(kind);
  const declaredLength = request.headers.get("content-length");
  if (cap !== null && declaredLength !== null && CONTENT_LENGTH.test(declaredLength)) {
    if (Number(declaredLength) > cap) {
      return jsonError(request, 413, "REQUEST_TOO_LARGE", "The upload form is too large.", {
        limit_bytes: cap,
      });
    }
  }

  const { getSession, getToken, fetchImpl = fetch, log = console.info } = dependencies;
  let session: BFFSession | null;
  try {
    session = await getSession(request.headers);
  } catch {
    return jsonError(request, 503, "AUTH_UNAVAILABLE", "Authentication is currently unavailable.");
  }
  if (!session) {
    log(
      JSON.stringify({
        event: "bff_authentication_denied",
        method: request.method,
        route: requestURL.pathname,
        reason: "session_invalid_or_expired",
      }),
    );
    return jsonError(request, 401, "UNAUTHENTICATED", "A valid session is required.");
  }

  const assertion = await getToken(request.headers).catch(() => null);
  if (!assertion) {
    return jsonError(request, 503, "AUTH_UNAVAILABLE", "Authentication is currently unavailable.");
  }

  const upstreamBase = process.env.GO_API_INTERNAL_URL?.trim();
  if (!upstreamBase) {
    return jsonError(request, 503, "API_UNAVAILABLE", "The application API is not configured.");
  }
  const upstream = new URL(upstreamBase);
  upstream.pathname = requestURL.pathname;
  upstream.search = requestURL.search;

  const requestHeaders = new Headers();
  for (const name of REQUEST_HEADERS) {
    const value = request.headers.get(name);
    if (value) requestHeaders.set(name, value);
  }
  requestHeaders.set("authorization", `Bearer ${assertion.token}`);

  const abortController = new AbortController();
  const abort = () => abortController.abort();
  request.signal.addEventListener("abort", abort, { once: true });
  const timeout = setTimeout(() => {
    abortController.abort();
  }, dependencies.timeoutMs ?? KNOWLEDGE_BFF_TIMEOUT_MS);

  let body: ReadableStream<Uint8Array> | undefined;
  let overflowed = false;
  if (requestHasBody(request.method) && request.body) {
    body =
      cap === null
        ? request.body
        : cappedBody(request.body, cap, () => {
            overflowed = true;
            abortController.abort();
          });
  }

  let upstreamResponse: Response;
  try {
    upstreamResponse = await fetchImpl(upstream, {
      method: request.method,
      headers: requestHeaders,
      body,
      duplex: "half",
      signal: abortController.signal,
      cache: "no-store",
      redirect: "manual",
    } as RequestInit & { duplex: "half" });
  } catch {
    if (overflowed) {
      return jsonError(request, 413, "REQUEST_TOO_LARGE", "The upload form is too large.", {
        limit_bytes: cap ?? 0,
      });
    }
    return jsonError(request, 503, "API_UNAVAILABLE", "The application API is unavailable.");
  } finally {
    clearTimeout(timeout);
  }

  const responseHeaders = new Headers();
  for (const name of RESPONSE_HEADERS) {
    const value = upstreamResponse.headers.get(name);
    if (value) responseHeaders.set(name, value);
  }
  if (!responseHeaders.has("cache-control")) {
    responseHeaders.set("cache-control", "no-store");
  }
  if (kind === "preview" && upstreamResponse.status === 200) {
    responseHeaders.set("x-content-type-options", "nosniff");
    responseHeaders.set(
      "content-security-policy",
      "default-src 'none'; sandbox",
    );
    responseHeaders.set("cross-origin-resource-policy", "same-origin");
  }
  log(
    JSON.stringify({
      event: "bff_request_forwarded",
      method: request.method,
      route: requestURL.pathname,
      status: upstreamResponse.status,
      auth_subject: session.user.id,
    }),
  );
  return new Response(upstreamResponse.body, {
    status: upstreamResponse.status,
    statusText: upstreamResponse.statusText,
    headers: responseHeaders,
  });
}
