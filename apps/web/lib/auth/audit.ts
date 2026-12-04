import "server-only";

import { createHmac, timingSafeEqual } from "node:crypto";
import { getServerPool } from "./server-auth";

export type SecurityEvent = {
  type: string;
  outcome: "success" | "failure" | "denied";
  actorUserID?: string | null;
  actorAuthSubject?: string | null;
  organizationID?: string | null;
  subject?: string | null;
  ipAddress?: string | null;
  requestID?: string | null;
  traceID?: string | null;
  metadata?: Record<string, unknown>;
};

export function hashAuditValue(value: string): string {
  const secret = process.env.BETTER_AUTH_SECRET;
  if (!secret) throw new Error("BETTER_AUTH_SECRET is required");
  return createHmac("sha256", secret).update(value).digest("hex");
}

export function trustedClientIP(request: Request): string {
  const expected = process.env.AUTH_INGRESS_SECRET ?? "";
  const supplied = request.headers.get("x-alulum-ingress-secret") ?? "";
  const expectedBytes = Buffer.from(expected);
  const suppliedBytes = Buffer.from(supplied);
  const trusted =
    expectedBytes.length > 0 &&
    expectedBytes.length === suppliedBytes.length &&
    timingSafeEqual(expectedBytes, suppliedBytes);
  const address = request.headers.get("x-alulum-client-ip")?.trim();
  return trusted && address ? address : "untrusted-ingress";
}

export async function recordSecurityEvent(event: SecurityEvent): Promise<void> {
  await getServerPool().query(
    `INSERT INTO security_audit_events (
       event_type, outcome, actor_user_id, actor_auth_subject, organization_id,
       subject_hash, ip_hash, request_id, trace_id, metadata
     ) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb)`,
    [
      event.type,
      event.outcome,
      event.actorUserID ?? null,
      event.actorAuthSubject ?? null,
      event.organizationID ?? null,
      event.subject ? hashAuditValue(event.subject) : null,
      event.ipAddress ? hashAuditValue(event.ipAddress) : null,
      event.requestID?.slice(0, 128) ?? null,
      event.traceID?.slice(0, 64) ?? null,
      JSON.stringify(event.metadata ?? {}),
    ],
  );
}
