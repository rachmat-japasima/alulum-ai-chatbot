import "server-only";

import { readinessResponse } from "@/lib/health/contract";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

// Compatibility alias for readiness: GET /api/health has the same contract as
// /api/health/ready (proxies Go /health/ready). Kept for existing callers.
export async function GET(): Promise<Response> {
  return readinessResponse();
}
