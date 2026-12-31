import assert from "node:assert/strict";
import { test } from "node:test";
import {
  dispatchSecurityAlert,
  type SecurityAlertSinkEvent,
} from "./security-alerts.ts";

test("email failure alert logs and dispatches to the durable sink", async () => {
  const logs: string[] = [];
  const sinkEvents: SecurityAlertSinkEvent[] = [];
  await dispatchSecurityAlert(
    {
      event: "mfa_disable_email_failed",
      errorCode: "email webhook returned HTTP 503",
      actorAuthSubject: "auth-user-1",
      sessionID: "session-1",
      metadata: { method: "totp" },
    },
    {
      log: (line) => logs.push(line),
      sink: async (event) => {
        sinkEvents.push(event);
      },
    },
  );
  assert.equal(sinkEvents.length, 1);
  assert.equal(sinkEvents[0].type, "authentication.mfa.email_failed");
  assert.equal(sinkEvents[0].metadata.alert_event, "mfa_disable_email_failed");
  assert.equal(sinkEvents[0].metadata.error_code, "email webhook returned HTTP 503");
  assert.equal(sinkEvents[0].metadata.method, "totp");
  assert.equal(JSON.parse(logs[0]).event, "mfa_disable_email_failed");
});

test("alert dispatch is bounded and never throws on sink failure or timeout", async () => {
  for (const sink of [
    async () => {
      throw new Error("DB_DOWN");
    },
    () => new Promise<void>(() => undefined),
  ]) {
    const logs: string[] = [];
    const started = Date.now();
    await dispatchSecurityAlert(
      { event: "mfa_disable_email_failed", errorCode: "EMAIL_FAILED" },
      { log: (line) => logs.push(line), sink, timeoutMs: 20 },
    );
    assert.equal(Date.now() - started < 500, true);
    assert.equal(
      logs.some((line) => JSON.parse(line).event === "security_alert_dispatch_failed"),
      true,
    );
  }
});
