import { NextResponse } from "next/server";
import { devAuthEnabled } from "@/lib/auth/session-cookie";

export const dynamic = "force-dynamic";

/**
 * Development-only bridge to the Go API's bearer credential. Production
 * builds always return 404 because devAuthEnabled() is false.
 */
export async function GET() {
  const token = process.env.ALULUM_API_DEV_TOKEN?.trim();
  const headers = { "Cache-Control": "no-store" };

  if (!devAuthEnabled() || !token) {
    return NextResponse.json(
      { error: { code: "NOT_FOUND", message: "Not found" } },
      { status: 404, headers },
    );
  }

  return NextResponse.json({ token }, { headers });
}
