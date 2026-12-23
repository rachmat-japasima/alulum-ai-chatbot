#!/usr/bin/env node
// Deterministic WAHA test double for DLV-07 local acceptance.
// Test-only. Host control publish is loopback-only; control listeners on the
// shared internal network require the test-only X-WAHA-Control-Token header.
// No session storage, no Redis, no live network.
import http from "node:http";
import crypto from "node:crypto";

const API_PORT = parsePort(process.env.WAHA_API_PORT ?? "3000", "WAHA_API_PORT");
const CONTROL_PORT = parsePort(process.env.WAHA_CONTROL_PORT ?? "18081", "WAHA_CONTROL_PORT");
const API_KEY = process.env.WAHA_API_KEY ?? "";
const CONTROL_TOKEN = process.env.WAHA_CONTROL_TOKEN ?? "";
const WEBHOOK_SECRET = process.env.WAHA_WEBHOOK_SECRET ?? "";
const WEBHOOK_URL = process.env.WAHA_WEBHOOK_URL ?? "";
const SESSION = process.env.WAHA_SESSION ?? "default";
const MAX_BODY_BYTES = 1024 * 1024;
const SCRIPTED_STATUSES = new Set([429, 503, 500, 502, 504, 400, 401, 403, 404, 422]);
const ACK_NUMERIC = Object.freeze({
  SERVER: 1,
  DEVICE: 2,
  READ: 3,
  PLAYED: 4,
  ERROR: -1,
  PENDING: 0,
});
const SESSION_STATUSES = new Set(["WORKING", "STARTING", "SCAN_QR_CODE", "STOPPED", "FAILED"]);
const MESSAGE_KEYS = ["fixture", "eventId", "session", "providerMessageId", "from", "timestamp", "body", "fromMe"];
const ACK_KEYS = ["fixture", "eventId", "session", "providerMessageId", "ackName"];
const SESSION_STATUS_KEYS = ["fixture", "eventId", "session", "status"];

if (!API_KEY || !CONTROL_TOKEN || !WEBHOOK_SECRET || !WEBHOOK_URL) {
  console.error("fake-waha: missing required environment configuration");
  process.exit(1);
}

function parsePort(value, name) {
  const port = Number(value);
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    console.error(`fake-waha: invalid ${name}`);
    process.exit(1);
  }
  return port;
}

let state = freshState();
let providerCounter = 1;

function freshState() {
  return {
    session: { name: SESSION, status: "STOPPED" },
    apiKeyRejections: 0,
    outbound: { requests: 0, succeeded: 0, failed: 0, timeouts: 0 },
    outboundCalls: [],
    sequence: [],
    fixturesDelivered: 0,
    inboundMessages: { total: 0, nullTo: 0 },
  };
}

function resetState() {
  state = freshState();
  providerCounter = 1;
}

function stateView() {
  return {
    session: { name: state.session.name, status: state.session.status },
    apiKeyRejections: state.apiKeyRejections,
    outbound: { ...state.outbound },
    outboundCalls: state.outboundCalls.map((call) => ({ ...call })),
    sequenceRemaining: state.sequence.length,
    fixturesDelivered: state.fixturesDelivered,
    inboundMessages: { ...state.inboundMessages },
  };
}

function safeLog(event, fields = {}) {
  // Safe fields only: event/counter/ID/outcome. Never body, text, headers, or secrets.
  console.log(JSON.stringify({ event, ...fields }));
}

function isPlainObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function hasOnlyKeys(value, allowed) {
  return Object.keys(value).every((key) => allowed.includes(key));
}

function safeEqual(left, right) {
  const a = Buffer.from(String(left), "utf8");
  const b = Buffer.from(String(right), "utf8");
  if (a.length !== b.length) {
    return false;
  }
  return crypto.timingSafeEqual(a, b);
}

function sendJson(res, status, body) {
  const payload = Buffer.from(JSON.stringify(body), "utf8");
  res.writeHead(status, {
    "content-type": "application/json",
    "content-length": String(payload.length),
  });
  res.end(payload);
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let size = 0;
    let settled = false;
    const fail = (status, code) => {
      if (settled) return;
      settled = true;
      reject(Object.assign(new Error(code), { status, code }));
    };
    req.on("data", (chunk) => {
      size += chunk.length;
      if (size > MAX_BODY_BYTES) {
        fail(413, "request-too-large");
        req.resume();
        return;
      }
      chunks.push(chunk);
    });
    req.on("end", () => {
      if (settled) return;
      settled = true;
      resolve(Buffer.concat(chunks));
    });
    req.on("error", () => fail(400, "invalid-request"));
    req.on("aborted", () => fail(400, "invalid-request"));
  });
}

async function readJsonObject(req, { allowEmpty = false } = {}) {
  const raw = await readBody(req);
  if (raw.length === 0) {
    if (allowEmpty) return {};
    throw Object.assign(new Error("invalid-request"), { status: 400, code: "invalid-request" });
  }
  let parsed;
  try {
    parsed = JSON.parse(raw.toString("utf8"));
  } catch {
    throw Object.assign(new Error("invalid-request"), { status: 400, code: "invalid-request" });
  }
  if (!isPlainObject(parsed)) {
    throw Object.assign(new Error("invalid-request"), { status: 400, code: "invalid-request" });
  }
  return parsed;
}

function validateSequence(payload) {
  if (!hasOnlyKeys(payload, ["steps"]) || !Array.isArray(payload.steps)) {
    return null;
  }
  const steps = [];
  for (const step of payload.steps) {
    if (!isPlainObject(step) || typeof step.kind !== "string") {
      return null;
    }
    if (step.kind === "success") {
      if (!hasOnlyKeys(step, ["kind", "providerMessageId"])) return null;
      if (step.providerMessageId !== undefined) {
        if (
          typeof step.providerMessageId !== "string" ||
          step.providerMessageId.length === 0 ||
          step.providerMessageId.length > 255
        ) {
          return null;
        }
      }
      steps.push(
        step.providerMessageId === undefined
          ? { kind: "success" }
          : { kind: "success", providerMessageId: step.providerMessageId },
      );
    } else if (step.kind === "status") {
      if (!hasOnlyKeys(step, ["kind", "status"])) return null;
      if (!Number.isInteger(step.status) || !SCRIPTED_STATUSES.has(step.status)) return null;
      steps.push({ kind: "status", status: step.status });
    } else if (step.kind === "timeout") {
      if (!hasOnlyKeys(step, ["kind", "holdMs"])) return null;
      if (!Number.isInteger(step.holdMs) || step.holdMs < 1 || step.holdMs > 30000) return null;
      steps.push({ kind: "timeout", holdMs: step.holdMs });
    } else {
      return null;
    }
  }
  return steps;
}

function validEventId(value) {
  return typeof value === "string" && value.length > 0 && value.length <= 255;
}

function validProviderMessageId(value) {
  return typeof value === "string" && value.length > 0 && value.length <= 255;
}

function buildEmit(raw) {
  if (!raw || typeof raw.fixture !== "string") {
    return { error: "invalid-request" };
  }
  if (raw.fixture === "message") {
    if (!hasOnlyKeys(raw, MESSAGE_KEYS)) return { error: "invalid-request" };
    if (
      !validEventId(raw.eventId) ||
      raw.session !== SESSION ||
      !validProviderMessageId(raw.providerMessageId) ||
      typeof raw.from !== "string" ||
      raw.from.length === 0 ||
      !(typeof raw.timestamp === "number" || typeof raw.timestamp === "string") ||
      typeof raw.body !== "string" ||
      typeof raw.fromMe !== "boolean"
    ) {
      return { error: "invalid-request" };
    }
    return {
      fixture: "message",
      eventId: raw.eventId,
      envelope: {
        id: raw.eventId,
        event: "message",
        session: raw.session,
        payload: {
          id: raw.providerMessageId,
          from: raw.from,
          // Real WAHA GOWS inbound message webhooks carry an explicit null to.
          to: null,
          timestamp: raw.timestamp,
          fromMe: raw.fromMe,
          body: raw.body,
        },
      },
    };
  }
  if (raw.fixture === "message.ack") {
    if (!hasOnlyKeys(raw, ACK_KEYS)) return { error: "invalid-request" };
    if (
      !validEventId(raw.eventId) ||
      raw.session !== SESSION ||
      !validProviderMessageId(raw.providerMessageId) ||
      typeof raw.ackName !== "string" ||
      !Object.prototype.hasOwnProperty.call(ACK_NUMERIC, raw.ackName)
    ) {
      return { error: "invalid-request" };
    }
    return {
      fixture: "message.ack",
      eventId: raw.eventId,
      envelope: {
        id: raw.eventId,
        event: "message.ack",
        session: raw.session,
        payload: {
          id: raw.providerMessageId,
          ack: ACK_NUMERIC[raw.ackName],
          ackName: raw.ackName,
        },
      },
    };
  }
  if (raw.fixture === "session.status") {
    if (!hasOnlyKeys(raw, SESSION_STATUS_KEYS)) return { error: "invalid-request" };
    if (
      !validEventId(raw.eventId) ||
      raw.session !== SESSION ||
      typeof raw.status !== "string" ||
      !SESSION_STATUSES.has(raw.status)
    ) {
      return { error: "invalid-request" };
    }
    state.session.status = raw.status;
    return {
      fixture: "session.status",
      eventId: raw.eventId,
      envelope: {
        id: raw.eventId,
        event: "session.status",
        session: raw.session,
        payload: { name: raw.session, status: raw.status },
      },
    };
  }
  return { error: "invalid-request" };
}

function extractWebhookResult(status, body) {
  if (isPlainObject(body) && isPlainObject(body.data) && typeof body.data.status === "string") {
    return body.data.status;
  }
  if (isPlainObject(body) && isPlainObject(body.error) && typeof body.error.code === "string") {
    return body.error.code;
  }
  return "error";
}

async function handleSendText(req, res) {
  const header = req.headers["x-api-key"];
  const provided = Array.isArray(header) ? "" : header ?? "";
  if (!provided || !safeEqual(provided, API_KEY)) {
    state.apiKeyRejections += 1;
    req.resume();
    safeLog("send_text_rejected", { outcome: "unauthorized" });
    sendJson(res, 401, { error: "unauthorized" });
    return;
  }

  let parsed;
  try {
    const raw = await readBody(req);
    parsed = JSON.parse(raw.toString("utf8"));
  } catch (error) {
    if (error && error.status === 413) {
      sendJson(res, 413, { error: "request-too-large" });
      return;
    }
    safeLog("send_text_rejected", { outcome: "invalid-request" });
    sendJson(res, 400, { error: "invalid-request" });
    return;
  }
  if (
    !isPlainObject(parsed) ||
    !hasOnlyKeys(parsed, ["session", "chatId", "text"]) ||
    typeof parsed.session !== "string" ||
    parsed.session.length === 0 ||
    parsed.session !== SESSION ||
    typeof parsed.chatId !== "string" ||
    parsed.chatId.length === 0 ||
    typeof parsed.text !== "string" ||
    parsed.text.length === 0
  ) {
    safeLog("send_text_rejected", { outcome: "invalid-request" });
    sendJson(res, 400, { error: "invalid-request" });
    return;
  }

  state.outbound.requests += 1;
  const step = state.sequence.length > 0 ? state.sequence.shift() : null;

  if (!step || step.kind === "success") {
    const providerMessageId = step?.providerMessageId || `wamid-harness-out-${providerCounter++}`;
    state.outbound.succeeded += 1;
    state.outboundCalls.push({ outcome: "success", httpStatus: 200, providerMessageId });
    safeLog("send_text", { outcome: "success", http_status: 200, provider_message_id: providerMessageId });
    sendJson(res, 200, { id: providerMessageId });
    return;
  }
  if (step.kind === "status") {
    state.outbound.failed += 1;
    state.outboundCalls.push({ outcome: "status", httpStatus: step.status, providerMessageId: null });
    safeLog("send_text", { outcome: "status", http_status: step.status, provider_message_id: null });
    sendJson(res, step.status, { error: "scripted-status" });
    return;
  }
  if (step.kind === "timeout") {
    state.outbound.timeouts += 1;
    state.outboundCalls.push({ outcome: "timeout", httpStatus: null, providerMessageId: null });
    safeLog("send_text", { outcome: "timeout", http_status: null, provider_message_id: null });
    const timer = setTimeout(() => {
      if (!res.destroyed) {
        res.socket?.destroy();
      }
    }, step.holdMs);
    res.on("close", () => clearTimeout(timer));
    return;
  }
}

function apiKeyAuthorized(req) {
  const header = req.headers["x-api-key"];
  const provided = Array.isArray(header) ? "" : header ?? "";
  return Boolean(provided) && safeEqual(provided, API_KEY);
}

function handleSessionStatus(req, res, sessionName) {
  if (!apiKeyAuthorized(req)) {
    state.apiKeyRejections += 1;
    safeLog("session_rejected", { outcome: "unauthorized" });
    sendJson(res, 401, { error: "unauthorized" });
    return;
  }
  if (sessionName !== null && sessionName !== SESSION) {
    sendJson(res, 404, { error: "not-found" });
    return;
  }
  const session = { name: SESSION, status: state.session.status };
  safeLog("session_read", { status: state.session.status });
  sendJson(res, 200, sessionName === null ? [session] : session);
}

async function handleApi(req, res) {
  const url = new URL(req.url ?? "/", "http://localhost");
  if ((url.pathname === "/health" || url.pathname === "/ping") && req.method === "GET") {
    sendJson(res, 200, { status: "ok" });
    return;
  }
  if ((url.pathname === "/api/sessions" || url.pathname === "/api/sessions/") && req.method === "GET") {
    handleSessionStatus(req, res, null);
    return;
  }
  if (url.pathname.startsWith("/api/sessions/") && req.method === "GET") {
    const encoded = url.pathname.slice("/api/sessions/".length);
    let sessionName;
    try {
      sessionName = decodeURIComponent(encoded);
    } catch {
      sendJson(res, 400, { error: "invalid-request" });
      return;
    }
    if (!sessionName || sessionName.includes("/")) {
      sendJson(res, 404, { error: "not-found" });
      return;
    }
    handleSessionStatus(req, res, sessionName);
    return;
  }
  if (url.pathname === "/api/sendText") {
    if (req.method !== "POST") {
      sendJson(res, 405, { error: "method-not-allowed" });
      return;
    }
    await handleSendText(req, res);
    return;
  }
  sendJson(res, 404, { error: "not-found" });
}

async function handleControl(req, res) {
  const url = new URL(req.url ?? "/", "http://localhost");
  const supplied =
    typeof req.headers["x-waha-control-token"] === "string"
      ? req.headers["x-waha-control-token"]
      : "";
  if (!supplied || !safeEqual(supplied, CONTROL_TOKEN)) {
    safeLog("control_auth_rejected", { outcome: "unauthorized" });
    sendJson(res, 401, { error: "unauthorized" });
    return;
  }
  if (url.pathname === "/__control/state") {
    if (req.method !== "GET") {
      sendJson(res, 405, { error: "method-not-allowed" });
      return;
    }
    sendJson(res, 200, stateView());
    return;
  }
  if (req.method !== "POST") {
    sendJson(res, 404, { error: "not-found" });
    return;
  }
  try {
    if (url.pathname === "/__control/reset") {
      const body = await readJsonObject(req, { allowEmpty: true });
      if (!hasOnlyKeys(body, [])) {
        sendJson(res, 400, { error: "invalid-request" });
        return;
      }
      resetState();
      safeLog("control_reset");
      sendJson(res, 200, { ok: true });
      return;
    }
    if (url.pathname === "/__control/outbound-sequence") {
      const body = await readJsonObject(req);
      const steps = validateSequence(body);
      if (!steps) {
        sendJson(res, 400, { error: "invalid-request" });
        return;
      }
      state.sequence = steps;
      sendJson(res, 200, { ok: true, remaining: state.sequence.length });
      return;
    }
    if (url.pathname === "/__control/emit") {
      const body = await readJsonObject(req);
      const built = buildEmit(body);
      if (built.error) {
        sendJson(res, 400, { error: "invalid-request" });
        return;
      }
      if (built.fixture === "message") {
        state.inboundMessages.total += 1;
        if (built.envelope.payload.to === null) state.inboundMessages.nullTo += 1;
      }
      const raw = Buffer.from(JSON.stringify(built.envelope), "utf8");
      const signature = crypto.createHmac("sha512", WEBHOOK_SECRET).update(raw).digest("hex");
      let response;
      try {
        response = await fetch(WEBHOOK_URL, {
          method: "POST",
          headers: {
            "content-type": "application/json",
            "content-length": String(raw.length),
            "X-Webhook-Hmac": signature,
            "X-Webhook-Hmac-Algorithm": "sha512",
          },
          body: raw,
          signal: AbortSignal.timeout(10000),
        });
      } catch {
        safeLog("webhook_emit", {
          fixture: built.fixture,
          event_id: built.eventId,
          outcome: "WEBHOOK_DELIVERY_FAILED",
        });
        sendJson(res, 502, { ok: false, error: "WEBHOOK_DELIVERY_FAILED" });
        return;
      }
      let responseBody;
      try {
        responseBody = await response.json();
      } catch {
        responseBody = null;
      }
      state.fixturesDelivered += 1;
      const result = extractWebhookResult(response.status, responseBody);
      safeLog("webhook_emit", {
        fixture: built.fixture,
        event_id: built.eventId,
        http_status: response.status,
        result,
      });
      sendJson(res, 200, { ok: true, httpStatus: response.status, result });
      return;
    }
    if (url.pathname === "/__control/probe-auth") {
      const body = await readJsonObject(req);
      if (!hasOnlyKeys(body, ["path", "apiKey"])) {
        sendJson(res, 400, { error: "invalid-request" });
        return;
      }
      if (body.path !== "/api/sendText") {
        sendJson(res, 400, { error: "invalid-request" });
        return;
      }
      if (body.apiKey !== undefined && typeof body.apiKey !== "string") {
        sendJson(res, 400, { error: "invalid-request" });
        return;
      }
      if (typeof body.apiKey === "string" && safeEqual(body.apiKey, API_KEY)) {
        sendJson(res, 400, { error: "invalid-request" });
        return;
      }
      const headers = { "content-type": "application/json" };
      if (typeof body.apiKey === "string") {
        headers["X-Api-Key"] = body.apiKey;
      }
      const probeBody = Buffer.from(
        JSON.stringify({ session: SESSION, chatId: "probe", text: "probe" }),
        "utf8",
      );
      let status;
      try {
        const probeResponse = await fetch(`http://127.0.0.1:${API_PORT}/api/sendText`, {
          method: "POST",
          headers: { ...headers, "content-length": String(probeBody.length) },
          body: probeBody,
          signal: AbortSignal.timeout(5000),
        });
        status = probeResponse.status;
        await probeResponse.arrayBuffer();
      } catch {
        sendJson(res, 502, { ok: false, error: "PROBE_FAILED" });
        return;
      }
      safeLog("probe_auth", { status });
      sendJson(res, 200, { status });
      return;
    }
    sendJson(res, 404, { error: "not-found" });
  } catch (error) {
    if (error && (error.status === 400 || error.status === 413)) {
      sendJson(res, error.status, { error: error.code || "invalid-request" });
      return;
    }
    safeLog("control_error", { outcome: "internal-error" });
    sendJson(res, 500, { error: "internal-error" });
  }
}

// Keep idle HTTP/1.1 connections alive longer than the default 5s so a
// keep-alive reuse race cannot turn the next outbox send into a spurious
// ambiguous write in deterministic acceptance runs. Set all HTTP timeouts
// consistently at construction so headers/request budgets do not undercut
// the keep-alive window.
const serverOptions = {
  keepAliveTimeout: 300_000,
  headersTimeout: 300_000,
  requestTimeout: 305_000,
};
const apiServer = http.createServer(serverOptions, (req, res) => {
  handleApi(req, res).catch(() => {
    if (!res.headersSent) sendJson(res, 500, { error: "internal-error" });
  });
});
const controlServer = http.createServer(serverOptions, (req, res) => {
  handleControl(req, res).catch(() => {
    if (!res.headersSent) sendJson(res, 500, { error: "internal-error" });
  });
});

for (const [server, label] of [
  [apiServer, "api"],
  [controlServer, "control"],
]) {
  server.on("error", () => {
    safeLog("waha_harness_error", { listener: label });
    process.exit(1);
  });
}

apiServer.listen(API_PORT, "0.0.0.0", () => {
  // Compose publishes control on host loopback 127.0.0.1:18081:18081; internal
  // containers on the shared network must still present X-WAHA-Control-Token.
  controlServer.listen(CONTROL_PORT, "0.0.0.0", () => {
    safeLog("waha_harness_started", {
      api_port: API_PORT,
      control_port: CONTROL_PORT,
      session: SESSION,
    });
  });
});

function shutdown() {
  apiServer.close();
  controlServer.close();
  setTimeout(() => process.exit(0), 100).unref();
}
process.on("SIGTERM", shutdown);
process.on("SIGINT", shutdown);
