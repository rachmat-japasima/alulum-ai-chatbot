export type SecurityAlert = {
  event: "mfa_disable_email_failed";
  errorCode: string;
  actorAuthSubject?: string | null;
  sessionID?: string | null;
  metadata?: Record<string, unknown>;
};

export type SecurityAlertSinkEvent = {
  type: "authentication.mfa.email_failed";
  outcome: "failure";
  actorAuthSubject?: string | null;
  sessionID?: string | null;
  actorResolution: "authenticated";
  metadata: Record<string, unknown>;
};

type AlertDependencies = {
  log?: (line: string) => void;
  sink?: (event: SecurityAlertSinkEvent) => Promise<void>;
  timeoutMs?: number;
};

const DEFAULT_ALERT_TIMEOUT_MS = 2000;

async function bounded(
  work: Promise<void>,
  timeoutMs: number,
): Promise<void> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    await Promise.race([
      work,
      new Promise<never>((_, reject) => {
        timer = setTimeout(
          () => reject(new Error("ALERT_DISPATCH_TIMEOUT")),
          timeoutMs,
        );
      }),
    ]);
  } finally {
    if (timer) clearTimeout(timer);
  }
}

/**
 * Logs a security alert and dispatches it to the durable observability sink.
 * Dispatch is bounded and self-contained: failures/timeouts never escape to
 * the caller and never roll back the completed authentication operation.
 */
export async function dispatchSecurityAlert(
  alert: SecurityAlert,
  dependencies: AlertDependencies = {},
): Promise<void> {
  const log = dependencies.log ?? ((line: string) => console.error(line));
  const timeoutMs = dependencies.timeoutMs ?? DEFAULT_ALERT_TIMEOUT_MS;
  const sinkEvent: SecurityAlertSinkEvent = {
    type: "authentication.mfa.email_failed",
    outcome: "failure",
    actorAuthSubject: alert.actorAuthSubject ?? null,
    sessionID: alert.sessionID ?? null,
    actorResolution: "authenticated",
    metadata: {
      alert_event: alert.event,
      error_code: alert.errorCode,
      ...(alert.metadata ?? {}),
    },
  };
  log(
    JSON.stringify({
      event: alert.event,
      error_code: alert.errorCode,
    }),
  );
  if (!dependencies.sink) return;
  try {
    await bounded(dependencies.sink(sinkEvent), timeoutMs);
  } catch (error) {
    log(
      JSON.stringify({
        event: "security_alert_dispatch_failed",
        alert_event: alert.event,
        error_code:
          error instanceof Error
            ? error.message.slice(0, 80)
            : "ALERT_DISPATCH_FAILED",
      }),
    );
  }
}
