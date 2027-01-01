// Deterministic local fake of the DeepSeek OCR endpoint used only by the
// opt-in local `ocr` Compose profile and offline selftest. No live provider,
// no API key, and no document content is logged or returned as real data.
import http from "node:http";

const PORT = Number(process.env.OCR_HARNESS_PORT || "8091");
const MAX_BODY = 12 * 1024 * 1024;
const ALLOWED_FIELDS = new Set(["purpose", "file"]);

function json(res, status, body) {
  const data = JSON.stringify(body);
  res.writeHead(status, {
    "content-type": "application/json",
    "content-length": Buffer.byteLength(data),
    "cache-control": "no-store",
  });
  res.end(data);
}

function parseMultipart(contentType, body) {
  const match = /^multipart\/form-data;\s*boundary=(?:"([^"]+)"|([^\s;]+))/i.exec(contentType || "");
  if (!match) return { error: "missing_multipart_boundary" };
  const boundary = `--${match[1] || match[2]}`;
  const raw = body.toString("utf8");
  const parts = raw.split(boundary);
  const fields = new Map();
  let filePart = null;
  for (const part of parts) {
    if (!part || part === "--\r\n" || part === "--" || part.startsWith("--")) continue;
    const trimmed = part.replace(/^\r?\n/, "").replace(/\r?\n$/, "");
    const headerEnd = trimmed.indexOf("\r\n\r\n");
    if (headerEnd < 0) return { error: "malformed_part" };
    const headers = trimmed.slice(0, headerEnd);
    const value = trimmed.slice(headerEnd + 4);
    const disp = /^content-disposition:\s*form-data;\s*name="([^"]+)"/i.exec(headers);
    if (!disp) return { error: "missing_field_name" };
    const name = disp[1];
    if (!ALLOWED_FIELDS.has(name)) return { error: "unexpected_field" };
    if (fields.has(name) && name !== "file") return { error: "duplicate_field" };
    if (name === "file") {
      const filename = /filename="([^"]*)"/i.exec(headers);
      if (!filename || !filename[1] || filename[1].includes("/") || filename[1].includes("\\")) {
        return { error: "invalid_filename" };
      }
      filePart = { filename: filename[1], bytes: Buffer.byteLength(value) };
    } else {
      fields.set(name, value.trim());
    }
  }
  if (fields.get("purpose") !== "text_recognition") return { error: "invalid_purpose" };
  if (!filePart || filePart.bytes <= 0) return { error: "missing_file" };
  return { ok: true, filename: filePart.filename };
}

function handle(req, res) {
  const url = new URL(req.url || "/", "http://ocr-harness");
  if (req.method === "GET" && (url.pathname === "/ping" || url.pathname === "/healthz")) {
    json(res, 200, { ok: true });
    return;
  }
  if (req.method !== "POST" || url.pathname !== "/v1/tools/ocr") {
    json(res, 404, { error: { code: "not_found", message: "not found" } });
    return;
  }
  if (!/^Bearer\s+\S+/.test(req.headers.authorization || "")) {
    json(res, 401, { error: { code: "invalid_api_key", message: "authentication failed" } });
    return;
  }
  let size = 0;
  const chunks = [];
  req.on("data", (chunk) => {
    size += chunk.length;
    if (size > MAX_BODY) {
      req.destroy();
      json(res, 413, { error: { code: "file_too_large", message: "payload too large" } });
      return;
    }
    chunks.push(chunk);
  });
  req.on("end", () => {
    if (size > MAX_BODY) return;
    const parsed = parseMultipart(req.headers["content-type"], Buffer.concat(chunks));
    if (!parsed.ok) {
      json(res, 400, { error: { code: "invalid_request", message: parsed.error } });
      return;
    }
    const text = `[Halaman 1]\nSynthetic local OCR fixture for ${parsed.filename}.`;
    json(res, 200, {
      id: "ocr-local-fixture",
      object: "ocr.result",
      created: Math.floor(Date.now() / 1000),
      purpose: "text_recognition",
      page_count: 1,
      pages: [{ index: 0, text, finish_reason: "stop" }],
      usage: { input_tokens: 0, output_tokens: 0, total_tokens: 0 },
    });
  });
  req.on("error", () => {
    if (!res.headersSent) json(res, 400, { error: { code: "invalid_request", message: "request failed" } });
  });
}

const server = http.createServer(handle);
server.listen(PORT, "0.0.0.0", () => {
  console.log(`fake-ocr listening port=${PORT}`);
});

function shutdown() {
  server.close(() => process.exit(0));
}
process.on("SIGTERM", shutdown);
process.on("SIGINT", shutdown);
