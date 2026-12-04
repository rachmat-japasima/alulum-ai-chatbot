import { setStaffStatus } from "@/lib/auth/staff-status";
import {
  enforceRateLimit,
  RateLimitExceededError,
} from "@/lib/auth/rate-limit";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function POST(request: Request): Promise<Response> {
  const body = (await request.json().catch(() => null)) as Partial<{
    target_user_id: string;
    status: string;
    current_password: string;
  }> | null;
  if (
    !body ||
    typeof body.target_user_id !== "string" ||
    typeof body.current_password !== "string" ||
    (body.status !== "active" && body.status !== "inactive")
  ) {
    return Response.json(
      { error: { code: "INVALID_REQUEST" } },
      { status: 400, headers: { "cache-control": "no-store" } },
    );
  }
  try {
    await enforceRateLimit(request, "staff_status", body.target_user_id);
    await setStaffStatus(request, {
      target_user_id: body.target_user_id,
      status: body.status,
      current_password: body.current_password,
    });
    return Response.json(
      { data: { status: body.status } },
      { headers: { "cache-control": "no-store" } },
    );
  } catch (error) {
    const code =
      error instanceof Error ? error.message : "STAFF_STATUS_UNAVAILABLE";
    const status =
      error instanceof RateLimitExceededError
        ? 429
        : code === "UNAUTHENTICATED" || code === "CURRENT_PASSWORD_INVALID"
          ? 401
          : code === "ORIGIN_FORBIDDEN" || code === "FORBIDDEN"
            ? 403
            : code === "INVALID_STAFF_TARGET"
              ? 400
              : code === "LAST_SUPER_ADMIN"
                ? 409
                : 503;
    return Response.json(
      { error: { code } },
      { status, headers: { "cache-control": "no-store" } },
    );
  }
}
