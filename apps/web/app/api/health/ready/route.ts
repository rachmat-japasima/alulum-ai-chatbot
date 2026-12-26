import "server-only";

import { readinessResponse } from "@/lib/health/contract";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

// Canonical web readiness: GET /api/health/ready. Proxies Go /health/ready
// (PostgreSQL, schema, Redis per Go policy) with a bounded timeout.
export async function GET(): Promise<Response> {
  return readinessResponse();
}
