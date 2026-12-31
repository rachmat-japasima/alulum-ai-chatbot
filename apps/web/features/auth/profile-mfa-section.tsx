"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import { Badge } from "@/components/ui/badge";
import { MfaDisableForm } from "./mfa-disable-form";
import { mfaStatusView } from "./mfa-policy-ui";

export function ProfileMfaSection({
  mfaEnabled,
  mfaRequired,
  canManageOptionalMfa,
  children,
}: {
  mfaEnabled: boolean;
  mfaRequired: boolean;
  canManageOptionalMfa: boolean;
  children: ReactNode;
}) {
  const [success, setSuccess] = useState<string | null>(null);
  const [roleBlockedMessage, setRoleBlockedMessage] = useState<string | null>(
    null,
  );
  const roleNoticeRef = useRef<HTMLParagraphElement>(null);

  useEffect(() => {
    if (roleBlockedMessage) roleNoticeRef.current?.focus();
  }, [roleBlockedMessage]);

  const effectiveEnabled = mfaEnabled && success === null;
  const view = mfaStatusView({
    mfaEnabled: effectiveEnabled,
    mfaRequired,
    canManageOptionalMfa,
  });
  const showDisableForm =
    effectiveEnabled && view.canDisable && roleBlockedMessage === null;

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-sm font-medium">Autentikasi dua faktor (MFA)</h3>
        <Badge variant={view.badgeVariant}>{view.label}</Badge>
      </div>

      {success ? (
        <p
          role="status"
          aria-live="polite"
          className="rounded-md border border-success/30 bg-success/10 px-3 py-2 text-sm text-success"
        >
          {success}
        </p>
      ) : null}

      {roleBlockedMessage ? (
        <p
          ref={roleNoticeRef}
          role="alert"
          tabIndex={-1}
          className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {roleBlockedMessage}
        </p>
      ) : null}

      {effectiveEnabled ? (
        <p className="text-sm text-muted-foreground">{view.description}</p>
      ) : null}

      {showDisableForm ? (
        <MfaDisableForm
          onSuccess={(message) => {
            setSuccess(message);
            setRoleBlockedMessage(null);
          }}
          onRoleBlocked={(message) => {
            setSuccess(null);
            setRoleBlockedMessage(message);
          }}
        />
      ) : null}

      {!effectiveEnabled ? <>{children}</> : null}
    </div>
  );
}
