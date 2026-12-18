#!/usr/bin/env node
// Deterministic embedding provider test double for Gate 3A local acceptance.
// Test-only. No external network, no persistent state, no provider keys.
// Emulates the exact Voyage and NeuralWatt request/response shapes used by
// services/api/internal/embedding:
//   POST {baseURL}/embeddings  Authorization: Bearer <test-only-token>
//   Voyage:    {model,input:[...],input_type:"document"|"query",output_dimension:1024}
//   NeuralWatt:{model,input:[...],dimensions:1024}
// Responses use the OpenAI/Voyage {model,data:[{index,embedding}],usage} shape.
// Vectors are deterministic, 1024-dimensional, finite, non-zero, L2-normalized.
import http from "node:http";
import crypto from "node:crypto";

const PORT = parsePort(process.env.EMBEDDING_HARNESS_PORT ?? "8090", "EMBEDDING_HARNESS_PORT");
const BIND = process.env.EMBEDDING_HARNESS_BIND ?? "0.0.0.0";
const MAX_BODY_BYTES = 8 * 1024 * 1024;
const DIMENSIONS = 1024;
const VOYAGE_MODELS = new Set(["voyage-4-lite", "voyage-4"]);
const NEURALWATT_MODELS = new Set(["qwen3-embedding-8b"]);
const ALLOWED_BODY_KEYS = new Set([
  "model",
  "input",
  "input_type",
  "output_dimension",
  "dimensions",
  "encoding_format",
]);

function parsePort(value, name) {
  const port = Number(value);
  if (!Number.isInteger(port) || port < 0 || port > 65535) {
    console.error(`fake-embedding: invalid ${name}`);
    process.exit(1);
  }
  return port;
}

function safeLog(event, fields = {}) {
  // Safe fields only: event/counter/provider/model/outcome. Never prompt text,
  // authorization headers, keys, or vectors.
  console.log(JSON.stringify({ event, ...fields }));
}

function sendJson(res, status, body) {
  const payload = Buffer.from(JSON.stringify(body), "utf8");
  res.writeHead(status, {
    "content-type": "application/json",
    "content-length": String(payload.length),
  });
  res.end(payload);
}

function isPlainObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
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
        fail(413, "request_too_large");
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
    req.on("error", () => fail(400, "invalid_request"));
    req.on("aborted", () => fail(400, "invalid_request"));
  });
}

async function readJsonObject(req) {
  const raw = await readBody(req);
  if (raw.length === 0) {
    throw Object.assign(new Error("invalid_request"), { status: 400, code: "invalid_request" });
  }
  let parsed;
  try {
    parsed = JSON.parse(raw.toString("utf8"));
  } catch {
    throw Object.assign(new Error("invalid_request"), { status: 400, code: "invalid_request" });
  }
  if (!isPlainObject(parsed)) {
    throw Object.assign(new Error("invalid_request"), { status: 400, code: "invalid_request" });
  }
  return parsed;
}

function providerForPath(pathname) {
  if (pathname.startsWith("/voyage/")) return "voyage";
  if (pathname.startsWith("/neuralwatt/")) return "neuralwatt";
  return "";
}

function providerForModel(model) {
  if (VOYAGE_MODELS.has(model)) return "voyage";
  if (NEURALWATT_MODELS.has(model)) return "neuralwatt";
  return "";
}

function validateRequest(body, pathProvider) {
  for (const key of Object.keys(body)) {
    if (!ALLOWED_BODY_KEYS.has(key)) {
      return { error: "invalid_request" };
    }
  }
  if (typeof body.model !== "string" || body.model.length === 0 || body.model.length > 120) {
    return { error: "invalid_request" };
  }
  const modelProvider = providerForModel(body.model);
  if (!modelProvider) {
    return { error: "invalid_model" };
  }
  if (pathProvider && pathProvider !== modelProvider) {
    return { error: "provider_model_mismatch" };
  }
  let inputs;
  if (typeof body.input === "string") {
    inputs = [body.input];
  } else if (Array.isArray(body.input)) {
    inputs = body.input;
  } else {
    return { error: "invalid_request" };
  }
  if (inputs.length === 0 || inputs.length > 256) {
    return { error: "invalid_input" };
  }
  for (const input of inputs) {
    if (typeof input !== "string" || input.trim().length === 0) {
      return { error: "invalid_input" };
    }
  }
  if (modelProvider === "voyage") {
    if (body.input_type !== "document" && body.input_type !== "query") {
      return { error: "invalid_request" };
    }
    if (body.output_dimension !== DIMENSIONS) {
      return { error: "invalid_dimensions" };
    }
  } else {
    if (body.dimensions !== DIMENSIONS) {
      return { error: "invalid_dimensions" };
    }
    if (body.input_type !== undefined || body.output_dimension !== undefined) {
      return { error: "invalid_request" };
    }
  }
  return { provider: modelProvider, model: body.model, inputs };
}

function tokenize(text) {
  return text.toLowerCase().match(/[\p{L}\p{N}]+/gu) ?? [];
}

function deterministicVector(text) {
  const vector = new Array(DIMENSIONS).fill(0);
  const tokens = tokenize(text);
  const features = tokens.length > 0 ? tokens : [`\u0000${text}`];
  for (const token of features) {
    for (let pass = 0; pass < 2; pass += 1) {
      const digest = crypto.createHash("sha256").update(`${pass}:${token}`, "utf8").digest();
      const index = digest.readUInt32BE(0) % DIMENSIONS;
      const sign = (digest[4] & 1) === 0 ? 1 : -1;
      vector[index] += sign;
    }
  }
  let sumSquares = 0;
  for (const value of vector) {
    sumSquares += value * value;
  }
  if (sumSquares === 0) {
    vector[0] = 1;
    sumSquares = 1;
  }
  const norm = Math.sqrt(sumSquares);
  for (let index = 0; index < DIMENSIONS; index += 1) {
    vector[index] /= norm;
  }
  return vector;
}

function estimateTokens(texts) {
  let total = 0;
  for (const text of texts) {
    total += Math.max(1, Math.ceil(Array.from(text).length / 4));
  }
  return total;
}

async function handle(req, res) {
  const url = new URL(req.url ?? "/", "http://embedding-harness");
  if (req.method === "GET" && (url.pathname === "/health" || url.pathname === "/ping")) {
    sendJson(res, 200, { status: "ok" });
    return;
  }
  if (req.method !== "POST" || !url.pathname.endsWith("/embeddings")) {
    sendJson(res, 404, { error: "not_found" });
    return;
  }
  const pathProvider = providerForPath(url.pathname);
  if (
    pathProvider === "" &&
    url.pathname !== "/embeddings" &&
    url.pathname !== "/v1/embeddings"
  ) {
    sendJson(res, 404, { error: "not_found" });
    return;
  }
  const authorization = req.headers.authorization ?? "";
  if (!authorization.startsWith("Bearer ") || authorization.slice(7).trim().length === 0) {
    sendJson(res, 401, { error: "unauthorized" });
    return;
  }
  const body = await readJsonObject(req);
  const validated = validateRequest(body, pathProvider);
  if (validated.error) {
    safeLog("embedding_harness_rejected", {
      provider: pathProvider || "unknown",
      reason: validated.error,
    });
    sendJson(res, 400, { error: validated.error });
    return;
  }
  const { provider, model, inputs } = validated;
  const data = inputs.map((text, index) => ({
    object: "embedding",
    index,
    embedding: deterministicVector(text),
  }));
  const tokens = estimateTokens(inputs);
  const usage =
    provider === "voyage"
      ? { total_tokens: tokens }
      : { prompt_tokens: tokens, total_tokens: tokens };
  sendJson(res, 200, {
    object: "list",
    data,
    model,
    usage,
  });
  safeLog("embedding_harness_served", {
    provider,
    model,
    inputs: inputs.length,
  });
}

const server = http.createServer((req, res) => {
  handle(req, res).catch((error) => {
    if (!res.headersSent) {
      if (error && (error.status === 400 || error.status === 413)) {
        sendJson(res, error.status, { error: error.code || "invalid_request" });
      } else {
        sendJson(res, 500, { error: "internal_error" });
      }
    }
    safeLog("embedding_harness_error", { outcome: "internal-error" });
  });
});

server.on("error", () => {
  safeLog("embedding_harness_error", { listener: "http" });
  process.exit(1);
});

server.listen(PORT, BIND, () => {
  const address = server.address();
  const port = typeof address === "object" && address ? address.port : PORT;
  safeLog("embedding_harness_started", {
    bind: BIND,
    port,
    dimensions: DIMENSIONS,
  });
});

function shutdown() {
  server.close();
  setTimeout(() => process.exit(0), 100).unref();
}
process.on("SIGTERM", shutdown);
process.on("SIGINT", shutdown);
