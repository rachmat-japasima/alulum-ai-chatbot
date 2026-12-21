#!/usr/bin/env node
// Deterministic contract self-test for scripts/local/fake-embedding.mjs.
// Starts the harness on an ephemeral loopback port, verifies exact provider
// request/response shapes and normalization, then stops it. No external network.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import path from "node:path";

const script = path.join(path.dirname(fileURLToPath(import.meta.url)), "fake-embedding.mjs");
const TEST_TOKEN = "selftest-fake-token";
const MARKER_TEXT = "SELFTEST_MARKER_TEXT_9f3c flight schedule";
const stdoutLines = [];
const stderrChunks = [];
let port = 0;
let readyResolve;
const ready = new Promise((resolve) => {
  readyResolve = resolve;
});
const child = spawn(process.execPath, [script], {
  env: {
    ...process.env,
    EMBEDDING_HARNESS_BIND: "127.0.0.1",
    EMBEDDING_HARNESS_PORT: "0",
  },
  stdio: ["ignore", "pipe", "pipe"],
});
child.stderr.on("data", (chunk) => stderrChunks.push(String(chunk)));
child.stdout.on("data", (chunk) => {
  for (const line of String(chunk).split("\n")) {
    if (!line.trim()) continue;
    stdoutLines.push(line);
    try {
      const parsed = JSON.parse(line);
      if (parsed.event === "embedding_harness_started" && Number.isInteger(parsed.port)) {
        port = parsed.port;
        readyResolve();
      }
    } catch {
      // Keep raw lines for the leak assertion; startup does not wait on them.
    }
  }
});

function fail(message) {
  throw new Error(message);
}

const timeout = setTimeout(() => fail("fake embedding harness did not start"), 5000);
try {
  await ready;
  clearTimeout(timeout);
  assert.ok(port > 0, "ephemeral port was not assigned");
  const base = `http://127.0.0.1:${port}`;

  async function post(path, body, { token = TEST_TOKEN, method = "POST" } = {}) {
    const headers = { "content-type": "application/json" };
    if (token !== null) headers.authorization = `Bearer ${token}`;
    return fetch(`${base}${path}`, {
      method,
      headers,
      body: method === "GET" ? undefined : typeof body === "string" ? body : JSON.stringify(body),
    });
  }

  let response = await fetch(`${base}/ping`);
  assert.equal(response.status, 200);
  assert.deepEqual(await response.json(), { status: "ok" });

  response = await post("/voyage/embeddings", {}, { token: null });
  assert.equal(response.status, 401, "missing bearer token must be rejected");

  response = await post("/neuralwatt/embeddings", {}, { token: "" });
  assert.equal(response.status, 401, "empty bearer token must be rejected");

  const voyageDocs = {
    model: "voyage-4-lite",
    input: [MARKER_TEXT, "second document about enrollment"],
    input_type: "document",
    output_dimension: 1024,
  };
  response = await post("/voyage/embeddings", voyageDocs);
  assert.equal(response.status, 200);
  const voyageBody = await response.json();
  assert.equal(voyageBody.model, "voyage-4-lite");
  assert.equal(voyageBody.data.length, 2);
  assert.equal(voyageBody.data[0].index, 0);
  assert.equal(voyageBody.data[1].index, 1);
  assert.ok(Number.isInteger(voyageBody.usage.total_tokens) && voyageBody.usage.total_tokens > 0);
  for (const item of voyageBody.data) {
    assert.equal(item.object, "embedding");
    assert.equal(item.embedding.length, 1024);
    let norm = 0;
    for (const value of item.embedding) {
      assert.ok(Number.isFinite(value) && Math.abs(value) <= 1, "vector values must be finite");
      norm += value * value;
    }
    assert.ok(Math.abs(Math.sqrt(norm) - 1) < 1e-6, "vector must be L2-normalized");
  }
  assert.notDeepEqual(voyageBody.data[0].embedding, voyageBody.data[1].embedding);

  response = await post("/voyage/embeddings", {
    model: "voyage-4-lite",
    input: [MARKER_TEXT],
    input_type: "query",
    output_dimension: 1024,
  });
  assert.equal(response.status, 200);
  const voyageQuery = await response.json();
  assert.deepEqual(
    voyageQuery.data[0].embedding,
    voyageBody.data[0].embedding,
    "same input text must produce the deterministic same vector",
  );

  response = await post("/voyage/embeddings", voyageDocs);
  const voyageAgain = await response.json();
  assert.deepEqual(
    voyageAgain.data[1].embedding,
    voyageBody.data[1].embedding,
    "repeated requests must be deterministic",
  );

  const neuralInput = [
    `Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery: ${MARKER_TEXT}`,
    "neuralwatt document fixture",
  ];
  response = await post("/neuralwatt/embeddings", {
    model: "qwen3-embedding-8b",
    input: neuralInput,
    dimensions: 1024,
  });
  assert.equal(response.status, 200);
  const neuralBody = await response.json();
  assert.equal(neuralBody.model, "qwen3-embedding-8b");
  assert.equal(neuralBody.data.length, 2);
  assert.equal(neuralBody.data[0].index, 0);
  assert.equal(neuralBody.data[1].index, 1);
  assert.equal(neuralBody.data[0].embedding.length, 1024);
  assert.ok(neuralBody.usage.prompt_tokens > 0);
  assert.equal(neuralBody.usage.prompt_tokens, neuralBody.usage.total_tokens);

  const rejected = [
    ["/voyage/embeddings", { model: "voyage-4-lite", input: [MARKER_TEXT], input_type: "document" }, 400],
    ["/voyage/embeddings", { model: "voyage-4-lite", input: [], input_type: "document", output_dimension: 1024 }, 400],
    ["/voyage/embeddings", { model: "voyage-4-lite", input: [MARKER_TEXT], input_type: "document", output_dimension: 768 }, 400],
    ["/voyage/embeddings", { model: "qwen3-embedding-8b", input: [MARKER_TEXT], input_type: "document", output_dimension: 1024 }, 400],
    ["/voyage/embeddings", { model: "voyage-4-lite", input: [MARKER_TEXT], input_type: "document", output_dimension: 1024, extra: true }, 400],
    ["/neuralwatt/embeddings", { model: "qwen3-embedding-8b", input: [MARKER_TEXT], dimensions: 768 }, 400],
    ["/neuralwatt/embeddings", { model: "qwen3-embedding-8b", input: [MARKER_TEXT], dimensions: 1024, input_type: "query" }, 400],
  ];
  for (const [path, body, expected] of rejected) {
    response = await post(path, body);
    assert.equal(response.status, expected, `expected ${expected} for ${path} ${JSON.stringify(body)}`);
  }
  response = await post("/voyage/embeddings", "{not-json");
  assert.equal(response.status, 400);
  response = await post("/voyage/embeddings", voyageDocs, { method: "GET" });
  assert.equal(response.status, 404);
  response = await post("/unknown/embeddings", voyageDocs);
  assert.equal(response.status, 404);

  const joinedLogs = stdoutLines.join("\n");
  assert.ok(!joinedLogs.includes(MARKER_TEXT), "harness logs leaked input text");
  assert.ok(!joinedLogs.includes(TEST_TOKEN), "harness logs leaked bearer token");
  console.log("fake-embedding selftest passed");
} finally {
  clearTimeout(timeout);
  child.kill("SIGTERM");
  await new Promise((resolve) => {
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      resolve();
    }, 2000);
    child.once("exit", () => {
      clearTimeout(timer);
      resolve();
    });
  });
  if (stderrChunks.length > 0) {
    console.error("harness stderr:", stderrChunks.join(""));
  }
}
