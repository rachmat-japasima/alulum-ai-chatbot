import "server-only";

import { listEducationUnits } from "@/lib/api/server.ts";
import { can } from "@/lib/auth/permissions";
import { requireApplicationSession } from "@/lib/auth/application-session";
import type { KnowledgeUnit } from "@/lib/api/knowledge.ts";

/**
 * Shared server data for knowledge pages: the authenticated session and, when
 * permitted, the unit labels used by filters and detail metadata.
 */
export async function knowledgePageContext(): Promise<{
  session: Awaited<ReturnType<typeof requireApplicationSession>>;
  units: KnowledgeUnit[];
}> {
  const session = await requireApplicationSession();
  let units: KnowledgeUnit[] = [];
  if (can(session, "education_units.read")) {
    try {
      const result = await listEducationUnits();
      units = result.units.map((unit) => ({ id: unit.id, name: unit.name }));
    } catch {
      // Knowledge still works without unit labels; the API enforces scope.
    }
  }
  return { session, units };
}
