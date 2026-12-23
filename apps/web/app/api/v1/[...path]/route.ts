import "server-only";

import { forwardToGo } from "@/lib/bff/forward";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export const GET = forwardToGo;
export const POST = forwardToGo;
export const PUT = forwardToGo;
export const PATCH = forwardToGo;
