#!/usr/bin/env python3
"""Opt-in live DeepSeek/ADK spike.

This is the controlled provider test described in the handover. It is NOT part
of the default test suite and makes a real paid provider call.

Prerequisites:
  AGENT_LIVE_PROVIDER_TEST=1
  AGENT_LLM_API_KEY (or DEEPSEEK_API_KEY) approved for this test
  AGENT_LLM_MODEL (optional, default deepseek/deepseek-chat)

The Go knowledge endpoint is replaced by a localhost stub that returns one
synthetic document, so the tool path is exercised without touching Go.

It never prints the API key or logs request/response content.
"""

from __future__ import annotations

import asyncio
import json
import os
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from runtime.config import Config  # noqa: E402
from runtime.engine import AgentEngine  # noqa: E402

CONVERSATION_ID = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"
GO_TOKEN = "spike-go-token"


class KnowledgeStub(BaseHTTPRequestHandler):
    seen: dict = {}

    def do_POST(self) -> None:  # noqa: N802 - http.server API
        if self.path != "/internal/v1/knowledge/search":
            self.send_error(404)
            return
        if self.headers.get("Authorization") != f"Bearer {GO_TOKEN}":
            self.send_error(401)
            return
        length = int(self.headers.get("Content-Length", "0"))
        body = json.loads(self.rfile.read(length) or b"{}")
        type(self).seen["body"] = body
        payload = {
            "results": [
                {
                    "chunk_id": "spike-chunk-1",
                    "document_id": "spike-doc-1",
                    "title": "Syarat PPDB (stub)",
                    "content": "Stub: syarat PPDB SD adalah dokumen yang telah dipublikasikan.",
                    "score": 1.0,
                }
            ]
        }
        data = json.dumps(payload).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_args) -> None:
        return


def require_enabled() -> str:
    if os.environ.get("AGENT_LIVE_PROVIDER_TEST") != "1":
        raise SystemExit(
            "Blocked: set AGENT_LIVE_PROVIDER_TEST=1 and use an explicitly approved credential."
        )
    key = os.environ.get("AGENT_LLM_API_KEY") or os.environ.get("DEEPSEEK_API_KEY")
    if not key:
        raise SystemExit("Blocked: no approved AGENT_LLM_API_KEY/DEEPSEEK_API_KEY is set.")
    return key


def main() -> int:
    api_key = require_enabled()
    model = os.environ.get("AGENT_LLM_MODEL", "deepseek/deepseek-chat")

    server = ThreadingHTTPServer(("127.0.0.1", 0), KnowledgeStub)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    port = server.server_address[1]

    config = Config(
        environment="spike",
        internal_token="spike-internal",
        llm_api_key=api_key,
        llm_model=model,
        go_internal_token=GO_TOKEN,
        go_api_base_url=f"http://127.0.0.1:{port}",
        session_db_url="memory",
        run_timeout_seconds=90,
        max_message_chars=20000,
    )
    request = SimpleNamespace(
        contract_version="1.1",
        request_id=f"spike-{os.getpid()}",
        trace_id="spike-trace",
        conversation_id=CONVERSATION_ID,
        channel="web",
        user_message="Apa syarat PPDB SD? Gunakan knowledge base.",
        locale="id-ID",
        context={},
        validated_scope={"type": "all_units", "education_unit_ids": []},
        allowed_tools=["search_knowledge"],
        response_mode="stream",
        timeout_ms=60000,
    )

    print(f"provider spike: model={model} (key not printed)")

    async def run() -> list[dict]:
        engine = AgentEngine(config)
        if not engine.ready:
            raise SystemExit(f"engine not ready: {engine.init_error}")
        events = []
        try:
            async for event in engine.run(request):
                events.append(event)
                print("event", event["event_type"], event["status"])
        finally:
            await engine.close()
        return events

    try:
        events = asyncio.run(run())
    finally:
        server.shutdown()

    event_types = [event["event_type"] for event in events]
    deltas = [event["content_delta"] for event in events if event["event_type"] == "message.delta"]
    tool_started = "tool.started" in event_types
    terminal = next(
        (event for event in reversed(events) if event["event_type"].startswith("run.")), None
    )
    terminal_type = terminal["event_type"] if terminal else None
    stub_body = KnowledgeStub.seen.get("body", {})

    print(f"stream chunks: {len(deltas)}")
    print(f"tool started: {tool_started}")
    print(f"knowledge request keys: {sorted(stub_body)}")
    print(f"terminal: {terminal_type}")

    failures = []
    if not deltas:
        failures.append("no message.delta content")
    if not tool_started:
        failures.append("search_knowledge was not invoked")
    if terminal_type != "run.completed":
        failures.append(f"terminal event was {terminal_type}")
    if "scope" in stub_body or "conversation_id" in stub_body:
        failures.append("knowledge request leaked scope fields")
    if failures:
        print("FAILED:", "; ".join(failures))
        return 1
    print("PASS: provider text, streaming, and search_knowledge invocation verified")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
