const UUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";
const IDEMPOTENCY_KEY = "[A-Za-z0-9._-]{1,128}";

const UUID_PATTERN = new RegExp(`^${UUID}$`, "u");
const LOOKUP_PATH = new RegExp(
  `^/api/v1/knowledge/intake-requests/${IDEMPOTENCY_KEY}$`,
  "u",
);

export const KNOWLEDGE_UPLOAD_BODY_LIMIT = 27_000_000;
export const KNOWLEDGE_EXTRACTION_BODY_LIMIT = 12_582_912;
export const KNOWLEDGE_BFF_TIMEOUT_MS = 125_000;

/**
 * Transport behavior required for one allowlisted route. `plain` keeps the
 * existing JSON-only POST rule; `upload` and `extraction` carry the approved
 * streaming caps; `source` and `preview` are raw-byte GETs.
 */
export type BFFRouteKind =
  | "plain"
  | "upload"
  | "extraction"
  | "source"
  | "preview"
  | "lookup";
const ADMIN_IDEMPOTENCY_KEY = new RegExp(`^${IDEMPOTENCY_KEY}$`, "u");

const ROUTES: Array<{
  method: string;
  pattern: RegExp;
  kind?: Exclude<BFFRouteKind, "plain">;
}> = [
  { method: "GET", pattern: /^\/api\/v1\/auth\/me$/u },
  { method: "GET", pattern: /^\/api\/v1\/education-units$/u },
  { method: "GET", pattern: /^\/api\/v1\/conversations$/u },
  { method: "POST", pattern: /^\/api\/v1\/conversations$/u },
  { method: "GET", pattern: new RegExp(`^/api/v1/conversations/${UUID}$`, "u") },
  { method: "GET", pattern: new RegExp(`^/api/v1/conversations/${UUID}/messages$`, "u") },
  { method: "POST", pattern: new RegExp(`^/api/v1/conversations/${UUID}/messages$`, "u") },
  { method: "GET", pattern: new RegExp(`^/api/v1/ai/runs/${UUID}$`, "u") },
  { method: "GET", pattern: /^\/api\/v1\/knowledge\/intake-policy$/u },
  { method: "GET", pattern: LOOKUP_PATH, kind: "lookup" },
  { method: "POST", pattern: /^\/api\/v1\/knowledge\/documents$/u, kind: "upload" },
  { method: "GET", pattern: /^\/api\/v1\/knowledge\/documents$/u },
  { method: "GET", pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}$`, "u") },
  { method: "GET", pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions$`, "u") },
  {
    method: "POST",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions$`, "u"),
    kind: "upload",
  },
  {
    method: "GET",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions/${UUID}$`, "u"),
  },
  {
    method: "GET",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions/${UUID}/extraction$`, "u"),
  },
  {
    method: "PUT",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions/${UUID}/extraction$`, "u"),
    kind: "extraction",
  },
  {
    method: "POST",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions/${UUID}/review$`, "u"),
  },
  {
    method: "POST",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions/${UUID}/publish$`, "u"),
  },
  {
    method: "POST",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions/${UUID}/reprocess$`, "u"),
  },
  {
    method: "GET",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions/${UUID}/source$`, "u"),
    kind: "source",
  },
  {
    method: "GET",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/versions/${UUID}/preview$`, "u"),
    kind: "preview",
  },
  {
    method: "POST",
    pattern: new RegExp(`^/api/v1/knowledge/documents/${UUID}/archive$`, "u"),
  },
  { method: "GET", pattern: /^\/api\/v1\/admin\/conversations$/u },
  { method: "GET", pattern: /^\/api\/v1\/admin\/conversations\/assignees$/u },
  { method: "GET", pattern: new RegExp(`^/api/v1/admin/conversations/${UUID}$`, "u") },
  { method: "GET", pattern: new RegExp(`^/api/v1/admin/conversations/${UUID}/messages$`, "u") },
  { method: "POST", pattern: new RegExp(`^/api/v1/admin/conversations/${UUID}/messages$`, "u") },
  { method: "POST", pattern: new RegExp(`^/api/v1/admin/conversations/${UUID}/takeover$`, "u") },
  { method: "POST", pattern: new RegExp(`^/api/v1/admin/conversations/${UUID}/reassign$`, "u") },
  { method: "POST", pattern: new RegExp(`^/api/v1/admin/conversations/${UUID}/return-to-ai$`, "u") },
  { method: "POST", pattern: new RegExp(`^/api/v1/admin/conversations/${UUID}/unit$`, "u") },
  { method: "GET", pattern: /^\/api\/v1\/admin\/users$/u },
  { method: "GET", pattern: new RegExp(`^/api/v1/admin/users/${UUID}$`, "u") },
  { method: "POST", pattern: new RegExp(`^/api/v1/admin/users/${UUID}/assignments$`, "u") },
  { method: "PATCH", pattern: new RegExp(`^/api/v1/admin/users/${UUID}/assignments/${UUID}$`, "u") },
  { method: "GET", pattern: /^\/api\/v1\/admin\/access-catalog$/u },
  { method: "GET", pattern: /^\/api\/v1\/admin\/audit-events$/u },
  { method: "GET", pattern: /^\/api\/v1\/admin\/monitoring\/snapshot$/u },
];

export function isValidAdminIdempotencyKey(value: string | null): boolean {
  return value !== null && ADMIN_IDEMPOTENCY_KEY.test(value);
}

export function requiresAdminIdempotencyKey(method: string, pathname: string): boolean {
  return (
    method !== "GET" &&
    method !== "HEAD" &&
    /^\/api\/v1\/admin\/(?:conversations\/|users\/)/u.test(pathname)
  );
}

export function isAllowedBFFRoute(method: string, pathname: string): boolean {
  return ROUTES.some(
    (route) => route.method === method && route.pattern.test(pathname),
  );
}

export function bffRouteKind(method: string, pathname: string): BFFRouteKind | null {
  const route = ROUTES.find(
    (candidate) => candidate.method === method && candidate.pattern.test(pathname),
  );
  if (!route) return null;
  return route.kind ?? "plain";
}

export function isKnowledgeBodyCapped(kind: BFFRouteKind): number | null {
  if (kind === "upload") return KNOWLEDGE_UPLOAD_BODY_LIMIT;
  if (kind === "extraction") return KNOWLEDGE_EXTRACTION_BODY_LIMIT;
  return null;
}

export function isValidKnowledgeUploadAttempt(value: string | null): boolean {
  if (value === null || !/^[0-9]{1,3}$/u.test(value)) return false;
  const attempt = Number(value);
  return attempt >= 1 && attempt <= 3;
}

export type BFFQueryError = {
  code: "INVALID_REQUEST" | "INVALID_ID";
  message: string;
  details?: Record<string, unknown>;
};

/**
 * The lookup endpoint is the only knowledge read with an operation-dependent
 * query contract. `operation` is always required; `document_id` is required
 * only for create_version and is rejected for create_document.
 */
export function knowledgeLookupQueryError(
  pathname: string,
  searchParams: URLSearchParams,
): BFFQueryError | null {
  if (!LOOKUP_PATH.test(pathname)) return null;
  const operation = (searchParams.get("operation") ?? "").trim();
  if (operation !== "create_document" && operation !== "create_version") {
    return {
      code: "INVALID_REQUEST",
      message: "The request is invalid.",
      details: {
        field: "operation",
        allowed: ["create_document", "create_version"],
      },
    };
  }
  const documentID = (searchParams.get("document_id") ?? "").trim();
  if (operation === "create_version") {
    if (!UUID_PATTERN.test(documentID)) {
      return {
        code: "INVALID_ID",
        message: "The resource ID is invalid.",
        details: { parameter: "document_id" },
      };
    }
    return null;
  }
  if (documentID !== "") {
    return {
      code: "INVALID_REQUEST",
      message: "The request is invalid.",
      details: { field: "document_id" },
    };
  }
  return null;
}

export function isTrustedBFFMutation(
  request: Request,
  expectedOrigin = process.env.BETTER_AUTH_URL,
): boolean {
  if (request.method === "GET" || request.method === "HEAD") return true;
  const origin = request.headers.get("origin")?.replace(/\/+$/u, "");
  const fetchSite = request.headers.get("sec-fetch-site");
  return Boolean(
    expectedOrigin &&
      origin === expectedOrigin.replace(/\/+$/u, "") &&
      fetchSite === "same-origin",
  );
}
