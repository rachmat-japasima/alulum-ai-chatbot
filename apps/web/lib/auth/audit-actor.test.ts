import assert from "node:assert/strict";
import test from "node:test";

import {
  anonymousSecurityAuditActor,
  authenticatedSecurityAuditActor,
} from "./audit-actor.ts";

test("authenticated audit actor uses only trusted session and database identity", () => {
  assert.deepEqual(
    authenticatedSecurityAuditActor(
      {
        user: { id: "00000000-0000-4000-8000-000000000011" },
        session: { id: "00000000-0000-4000-8000-000000000012" },
      },
      {
        application_user_id: "00000000-0000-4000-8000-000000000013",
        organization_id: "00000000-0000-4000-8000-000000000014",
      },
    ),
    {
      actorUserID: "00000000-0000-4000-8000-000000000013",
      actorAuthSubject: "00000000-0000-4000-8000-000000000011",
      organizationID: "00000000-0000-4000-8000-000000000014",
      sessionID: "00000000-0000-4000-8000-000000000012",
      actorResolution: "authenticated",
    },
  );
});

test("anonymous audit actor never invents identity", () => {
  assert.deepEqual(anonymousSecurityAuditActor(), {
    actorUserID: null,
    actorAuthSubject: null,
    organizationID: null,
    sessionID: null,
    actorResolution: "anonymous",
  });
});
