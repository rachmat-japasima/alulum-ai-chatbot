const UUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";

const ROUTES: Array<{ method: string; pattern: RegExp }> = [
  { method: "GET", pattern: /^\/api\/v1\/auth\/me$/u },
  { method: "GET", pattern: /^\/api\/v1\/education-units$/u },
  { method: "GET", pattern: /^\/api\/v1\/conversations$/u },
  { method: "POST", pattern: /^\/api\/v1\/conversations$/u },
  { method: "GET", pattern: new RegExp(`^/api/v1/conversations/${UUID}$`, "u") },
  { method: "GET", pattern: new RegExp(`^/api/v1/conversations/${UUID}/messages$`, "u") },
  { method: "POST", pattern: new RegExp(`^/api/v1/conversations/${UUID}/messages$`, "u") },
  { method: "GET", pattern: new RegExp(`^/api/v1/ai/runs/${UUID}$`, "u") },
];

export function isAllowedBFFRoute(method: string, pathname: string): boolean {
  return ROUTES.some(
    (route) => route.method === method && route.pattern.test(pathname),
  );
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
