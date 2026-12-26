import "server-only";

import { livenessResponse } from "@/lib/health/contract";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

// Canonical web liveness: GET /api/health/live. Independent of Go API,
// PostgreSQL, Redis, and ADK; safe to use for process healthchecks.
export async function GET(): Promise<Response> {
  return livenessResponse();
}
