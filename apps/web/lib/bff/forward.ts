import "server-only";

import {
  getServerAuth,
  getSessionFromHeaders,
} from "@/lib/auth/server-auth";
import { isAllowedBFFRoute, isTrustedBFFMutation } from "./policy.ts";

const REQUEST_HEADERS = [
  "accept",
  "content-type",
  "idempotency-key",
  "last-event-id",
  "x-request-id",
  "x-trace-id",
];

const RESPONSE_HEADERS = [
  "cache-control",
  "content-type",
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

function jsonError(status: number, code: string, message: string): Response {
  return Response.json(
    { error: { code, message } },
    { status, headers: { "cache-control": "no-store" } },
  );
}

export async function forwardToGo(request: Request): Promise<Response> {
  const requestURL = new URL(request.url);
  if (!isAllowedBFFRoute(request.method, requestURL.pathname)) {
    return jsonError(404, "NOT_FOUND", "The requested resource was not found.");
  }
  if (!isTrustedBFFMutation(request)) {
    return jsonError(403, "ORIGIN_FORBIDDEN", "The request origin is not allowed.");
  }
  if (request.method === "POST" && !(request.headers.get("content-type") ?? "").startsWith("application/json")) {
    return jsonError(415, "UNSUPPORTED_MEDIA_TYPE", "JSON content is required.");
  }

  const auth = getServerAuth();
  let session;
  try {
    session = await getSessionFromHeaders(request.headers);
  } catch {
    return jsonError(503, "AUTH_UNAVAILABLE", "Authentication is currently unavailable.");
  }
  if (!session) {
    console.warn(
      JSON.stringify({
        event: "bff_authentication_denied",
        method: request.method,
        route: requestURL.pathname,
        reason: "session_invalid_or_expired",
      }),
    );
    return jsonError(401, "UNAUTHENTICATED", "A valid session is required.");
  }

  const assertion = await auth.api
    .getToken({ headers: request.headers })
    .catch(() => null);
  if (!assertion) {
    return jsonError(503, "AUTH_UNAVAILABLE", "Authentication is currently unavailable.");
  }

  const upstreamBase = process.env.GO_API_INTERNAL_URL?.trim();
  if (!upstreamBase) {
    return jsonError(503, "API_UNAVAILABLE", "The application API is not configured.");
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

  let upstreamResponse: Response;
  try {
    upstreamResponse = await fetch(upstream, {
      method: request.method,
      headers: requestHeaders,
      body:
        request.method === "GET" || request.method === "HEAD"
          ? undefined
          : request.body,
      duplex: "half",
      signal: request.signal,
      cache: "no-store",
      redirect: "manual",
    } as RequestInit & { duplex: "half" });
  } catch {
    return jsonError(503, "API_UNAVAILABLE", "The application API is unavailable.");
  }

  const responseHeaders = new Headers();
  for (const name of RESPONSE_HEADERS) {
    const value = upstreamResponse.headers.get(name);
    if (value) responseHeaders.set(name, value);
  }
  responseHeaders.set("cache-control", "no-store");
  console.info(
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
