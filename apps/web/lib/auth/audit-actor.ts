import type { SecurityAuditActorContext } from "./audit.ts";

export type TrustedAuthenticationSession = {
  user: { id: string };
  session: { id: string };
};

export type ApplicationAuditIdentity = {
  application_user_id: string;
  organization_id: string;
};

export function anonymousSecurityAuditActor(): SecurityAuditActorContext {
  return {
    actorUserID: null,
    actorAuthSubject: null,
    organizationID: null,
    sessionID: null,
    actorResolution: "anonymous",
  };
}

export function authenticatedSecurityAuditActor(
  session: TrustedAuthenticationSession,
  identity: ApplicationAuditIdentity,
): SecurityAuditActorContext {
  return {
    actorUserID: identity.application_user_id,
    actorAuthSubject: session.user.id,
    organizationID: identity.organization_id,
    sessionID: session.session.id,
    actorResolution: "authenticated",
  };
}
