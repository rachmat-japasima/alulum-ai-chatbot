// Offline contract self-test for scripts/local/fake-ocr.mjs (no network).
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import net from "node:net";
import path from "node:path";
import { fileURLToPath } from "node:url";

const script = path.join(path.dirname(fileURLToPath(import.meta.url)), "fake-ocr.mjs");
const port = await new Promise((resolve, reject) => {
  const probe = net.createServer();
  probe.once("error", reject);
  probe.listen(0, "127.0.0.1", () => {
    const p = probe.address().port;
    probe.close(() => resolve(p));
  });
});

const child = spawn(process.execPath, [script], {
  env: { ...process.env, OCR_HARNESS_PORT: String(port) },
  stdio: ["ignore", "pipe", "pipe"],
});

let output = "";
child.stdout.on("data", (chunk) => (output += chunk.toString()));
child.stderr.on("data", (chunk) => (output += chunk.toString()));

const base = `http://127.0.0.1:${port}`;
async function waitReady() {
  for (let i = 0; i < 100; i += 1) {
    try {
      const res = await fetch(`${base}/ping`);
      if (res.ok) return;
    } catch {}
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("fake-ocr did not become ready");
}

try {
  await waitReady();
  const ping = await fetch(`${base}/ping`);
  assert.equal(ping.status, 200);
  assert.deepEqual(await ping.json(), { ok: true });

  const valid = new FormData();
  valid.append("purpose", "text_recognition");
  valid.append("file", new Blob([Buffer.from("%PDF-1.4 synthetic")], { type: "application/pdf" }), "source.pdf");
  const ok = await fetch(`${base}/v1/tools/ocr`, {
    method: "POST",
    headers: { authorization: "Bearer local-test-only-not-a-real-ocr-key" },
    body: valid,
  });
  assert.equal(ok.status, 200);
  const body = await ok.json();
  assert.equal(body.object, "ocr.result");
  assert.equal(body.purpose, "text_recognition");
  assert.equal(body.page_count, 1);
  assert.equal(body.pages.length, 1);
  assert.equal(body.pages[0].index, 0);
  assert.equal(body.pages[0].finish_reason, "stop");
  assert.match(body.pages[0].text, /^\[Halaman 1\]/);

  const extras = new FormData();
  extras.append("purpose", "text_recognition");
  extras.append("file", new Blob([Buffer.from("x")], { type: "image/png" }), "source.png");
  extras.append("prompt", "must-not-exist");
  const extraRes = await fetch(`${base}/v1/tools/ocr`, {
    method: "POST",
    headers: { authorization: "Bearer local-test-only-not-a-real-ocr-key" },
    body: extras,
  });
  assert.equal(extraRes.status, 400);

  const wrongPurpose = new FormData();
  wrongPurpose.append("purpose", "rich_layout_recognition");
  wrongPurpose.append("file", new Blob([Buffer.from("x")], { type: "image/png" }), "source.png");
  const wrongRes = await fetch(`${base}/v1/tools/ocr`, {
    method: "POST",
    headers: { authorization: "Bearer local-test-only-not-a-real-ocr-key" },
    body: wrongPurpose,
  });
  assert.equal(wrongRes.status, 400);

  const noAuth = await fetch(`${base}/v1/tools/ocr`, { method: "POST", body: valid });
  assert.equal(noAuth.status, 401);

  const missingFile = new FormData();
  missingFile.append("purpose", "text_recognition");
  const missingRes = await fetch(`${base}/v1/tools/ocr`, {
    method: "POST",
    headers: { authorization: "Bearer local-test-only-not-a-real-ocr-key" },
    body: missingFile,
  });
  assert.equal(missingRes.status, 400);

  assert.equal(output.includes("Synthetic local OCR fixture"), false, "server must not log fixture text");
  console.log("fake-ocr selftest passed");
} finally {
  child.kill("SIGTERM");
}
