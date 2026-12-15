#!/usr/bin/env python3
"""Opt-in bounded live DeepSeek/ADK provider spike.

This is the controlled provider test described in the handover. It is NOT part
of the default test suite and makes real paid provider calls (at most 4 by
default; never more than 12). It is opt-in and requires an explicitly approved
credential:

  AGENT_LIVE_PROVIDER_TEST=1
  AGENT_LLM_API_KEY (or DEEPSEEK_API_KEY)
  AGENT_LLM_MODEL (optional, default deepseek/deepseek-chat)

Checks in order:
1. Tool calling + text + streaming + evidence + token usage through AgentEngine
   with a localhost knowledge stub (2 model calls: tool selection + answer).
2. Structured output through a separate ADK Agent with output_schema (1 call).
3. Request-budget timeout at 150 ms through AgentEngine (at most 1 call).
4. Localhost failing-provider error path through ADK/LiteLLM (0 external calls).

It never prints the API key, prompts, answers, or raw request/response payloads.
"""

from __future__ import annotations

import argparse
import asyncio
import json
import logging
import os
import sys
import threading
import time
import uuid
from dataclasses import replace
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

from google.adk.agents import Agent
from pydantic import BaseModel

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
sys.path.insert(0, str(Path(__file__).resolve().parent))

from live_support import (  # noqa: E402
    CallBudget,
    build_engine,
    estimate_cost_usd,
    make_request,
    suppress_library_output,
)

from runtime.config import Config  # noqa: E402

CONVERSATION_ID = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"
GO_TOKEN = "spike-go-token"
UNIT_ID = "0190f5b0-0000-7000-8000-000000000001"
CHUNK_ID = "0190f5b0-0000-7000-8000-000000000201"
DOCUMENT_ID = "0190f5b0-0000-7000-8000-000000000101"

SECRET_MARKER = "local-provider-error-detail-must-not-leak"


class KnowledgeStub(BaseHTTPRequestHandler):
    seen: dict[str, Any] = {}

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
                    "chunk_id": CHUNK_ID,
                    "document_id": DOCUMENT_ID,
                    "title": "Syarat PPDB SD (Sintetis)",
                    "content": (
                        "Sintetis: Syarat pendaftaran PPDB SD meliputi akta kelahiran anak, "
                        "kartu keluarga, dan usia minimal enam tahun pada saat pendaftaran."
                    ),
                    "score": 1.0,
                    "education_unit_id": UNIT_ID,
                }
            ]
        }
        data = json.dumps(payload).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_args: Any) -> None:
        return


class FailingProviderStub(BaseHTTPRequestHandler):
    requests = 0

    def do_POST(self) -> None:  # noqa: N802 - http.server API
        type(self).requests += 1
        length = int(self.headers.get("Content-Length", "0"))
        self.rfile.read(length)
        data = json.dumps({"error": {"message": SECRET_MARKER}}).encode()
        self.send_response(500)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_args: Any) -> None:
        return


class StructuredProbe(BaseModel):
    locale: str
    answer: str


def require_enabled() -> str:
    if os.environ.get("AGENT_LIVE_PROVIDER_TEST") != "1":
        raise SystemExit(
            "Blocked: set AGENT_LIVE_PROVIDER_TEST=1 and use an explicitly approved credential."
        )
    key = os.environ.get("AGENT_LLM_API_KEY") or os.environ.get("DEEPSEEK_API_KEY")
    if not key:
        raise SystemExit("Blocked: no approved AGENT_LLM_API_KEY/DEEPSEEK_API_KEY is set.")
    return key


def _base_config(api_key: str, model: str, *, streaming: bool = True) -> Config:
    return Config(
        environment="spike",
        internal_token="spike-internal",
        llm_api_key=api_key,
        llm_model=model,
        llm_timeout_seconds=30,
        llm_max_retries=0,
        llm_streaming=streaming,
        run_timeout_seconds=90,
        max_message_chars=20000,
        go_internal_token=GO_TOKEN,
        session_db_url="memory",
    )


async def _collect(engine, request) -> tuple[list[dict[str, Any]], str]:
    events: list[dict[str, Any]] = []
    parts: list[str] = []
    with suppress_library_output():
        async for event in engine.run(request):
            events.append(event)
            if event.get("event_type") == "message.delta":
                parts.append(str(event.get("content_delta") or ""))
    return events, "".join(parts)


def _terminal(events: list[dict[str, Any]]) -> dict[str, Any] | None:
    return next(
        (
            event
            for event in reversed(events)
            if str(event.get("event_type", "")).startswith("run.")
        ),
        None,
    )


async def check_tool_streaming_text(api_key: str, model: str, budget: CallBudget) -> dict[str, Any]:
    server = ThreadingHTTPServer(("127.0.0.1", 0), KnowledgeStub)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    port = server.server_address[1]
    config = replace(
        _base_config(api_key, model, streaming=True),
        go_api_base_url=f"http://127.0.0.1:{port}",
    )
    before_calls = budget.calls
    before_in = budget.input_tokens
    before_out = budget.output_tokens
    engine, http = build_engine(config, budget)
    started = time.monotonic()
    try:
        request = make_request(
            request_id=f"spike-{os.getpid()}",
            conversation_id=CONVERSATION_ID,
            user_message=(
                "Apa syarat PPDB SD? Gunakan knowledge base dan jawab dalam dua kalimat singkat."
            ),
            timeout_ms=60000,
            trace_id="spike-trace",
        )
        events, answer = await _collect(engine, request)
    finally:
        await engine.close()
        await http.aclose()
        server.shutdown()
        server.server_close()
    terminal = _terminal(events) or {}
    event_types = [event.get("event_type") for event in events]
    deltas = [event for event in events if event.get("event_type") == "message.delta"]
    evidence = []
    for event in events:
        if event.get("event_type") == "message.completed":
            for item in event.get("evidence") or []:
                if isinstance(item, dict) and item.get("source_id"):
                    evidence.append(item["source_id"])
    body = KnowledgeStub.seen.get("body", {})
    input_delta = budget.input_tokens - before_in
    output_delta = budget.output_tokens - before_out
    result = {
        "check": "tool_streaming_text",
        "passed": bool(
            terminal.get("event_type") == "run.completed"
            and len(deltas) >= 2
            and "tool.started" in event_types
            and "tool.completed" in event_types
            and CHUNK_ID in evidence
            and bool(answer)
            and not (set(body) - {"request_id", "query", "limit"})
            and "scope" not in body
            and "conversation_id" not in body
        ),
        "terminal_event": terminal.get("event_type"),
        "terminal_status": terminal.get("status"),
        "error_code": terminal.get("error_code"),
        "tool_started": "tool.started" in event_types,
        "tool_completed": "tool.completed" in event_types,
        "streaming_delta_count": len(deltas),
        "streaming_observed": len(deltas) >= 2,
        "evidence_source_ids": evidence,
        "knowledge_request_keys": sorted(body),
        "answer_chars": len(answer),
        "model_calls": budget.calls - before_calls,
        "observed_input_tokens": input_delta,
        "observed_output_tokens": output_delta,
        "usage_event": terminal.get("usage"),
        "estimated_cost_usd": estimate_cost_usd(model, input_delta, output_delta),
        "duration_ms": round((time.monotonic() - started) * 1000),
    }
    return result


async def check_structured_output(api_key: str, model: str, budget: CallBudget) -> dict[str, Any]:
    config = _base_config(api_key, model, streaming=False)
    before_calls = budget.calls
    before_in = budget.input_tokens
    before_out = budget.output_tokens
    engine, http = build_engine(
        config,
        budget,
        agent_builder=lambda *, model, tools: Agent(
            name="structured_output_spike",
            model=model,
            instruction=(
                "Jawab singkat dalam Bahasa Indonesia. Isi field locale dengan id-ID dan "
                "field answer dengan satu kalimat bahwa informasi PPDB tersedia di sekolah."
            ),
            output_schema=StructuredProbe,
        ),
    )
    started = time.monotonic()
    try:
        request = make_request(
            request_id=f"spike-structured-{os.getpid()}",
            conversation_id=str(uuid.uuid5(uuid.NAMESPACE_URL, "spike-structured-output")),
            user_message="Berikan jawaban terstruktur singkat tentang ketersediaan informasi PPDB.",
            timeout_ms=60000,
            trace_id="spike-structured-trace",
        )
        events, text = await _collect(engine, request)
    finally:
        await engine.close()
        await http.aclose()
    terminal = _terminal(events) or {}
    parsed = None
    try:
        parsed = StructuredProbe.model_validate_json(text)
    except Exception:  # noqa: BLE001 - sanitized boolean only
        parsed = None
    input_delta = budget.input_tokens - before_in
    output_delta = budget.output_tokens - before_out
    return {
        "check": "structured_output",
        "passed": bool(
            terminal.get("event_type") == "run.completed"
            and parsed is not None
            and parsed.locale == "id-ID"
            and bool(parsed.answer)
        ),
        "terminal_event": terminal.get("event_type"),
        "terminal_status": terminal.get("status"),
        "error_code": terminal.get("error_code"),
        "schema_valid": parsed is not None,
        "locale_valid": bool(parsed is not None and parsed.locale == "id-ID"),
        "answer_chars": len(parsed.answer) if parsed is not None else len(text),
        "model_calls": budget.calls - before_calls,
        "observed_input_tokens": input_delta,
        "observed_output_tokens": output_delta,
        "usage_event": terminal.get("usage"),
        "estimated_cost_usd": estimate_cost_usd(model, input_delta, output_delta),
        "duration_ms": round((time.monotonic() - started) * 1000),
    }


async def check_timeout(api_key: str, model: str, budget: CallBudget) -> dict[str, Any]:
    config = replace(
        _base_config(api_key, model, streaming=True),
        go_api_base_url="http://127.0.0.1:9",
    )
    before_calls = budget.calls
    engine, http = build_engine(config, budget)
    started = time.monotonic()
    try:
        request = make_request(
            request_id=f"spike-timeout-{os.getpid()}",
            conversation_id=str(uuid.uuid5(uuid.NAMESPACE_URL, "spike-timeout")),
            user_message="Halo, berikan sapaan singkat.",
            timeout_ms=150,
            trace_id="spike-timeout-trace",
        )
        events, _answer = await _collect(engine, request)
    finally:
        await engine.close()
        await http.aclose()
    terminal = _terminal(events) or {}
    return {
        "check": "timeout",
        "passed": bool(
            terminal.get("event_type") == "run.failed"
            and terminal.get("status") == "timed_out"
            and terminal.get("error_code") == "TIMEOUT"
        ),
        "terminal_event": terminal.get("event_type"),
        "terminal_status": terminal.get("status"),
        "error_code": terminal.get("error_code"),
        "timeout_ms": 150,
        "model_calls": budget.calls - before_calls,
        "duration_ms": round((time.monotonic() - started) * 1000),
    }


async def check_local_provider_error(api_key: str, model: str) -> dict[str, Any]:
    """Exercise ADK/LiteLLM failure handling against localhost, not DeepSeek."""
    server = ThreadingHTTPServer(("127.0.0.1", 0), FailingProviderStub)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    port = server.server_address[1]
    fake_key = "local-error-test-key-not-secret"
    config = Config(
        environment="spike",
        internal_token="spike-internal",
        llm_api_key=fake_key,
        llm_model=model,
        llm_api_base=f"http://127.0.0.1:{port}",
        llm_timeout_seconds=5,
        llm_max_retries=0,
        llm_streaming=True,
        run_timeout_seconds=10,
        go_internal_token=GO_TOKEN,
        go_api_base_url="http://127.0.0.1:9",
        session_db_url="memory",
    )
    local_budget = CallBudget(max_calls=2)
    engine, http = build_engine(config, local_budget)
    started = time.monotonic()
    try:
        request = make_request(
            request_id=f"spike-local-error-{os.getpid()}",
            conversation_id=str(uuid.uuid5(uuid.NAMESPACE_URL, "spike-local-error")),
            user_message="Halo.",
            timeout_ms=5000,
            trace_id="spike-local-error-trace",
        )
        events, _answer = await _collect(engine, request)
    finally:
        await engine.close()
        await http.aclose()
        server.shutdown()
        server.server_close()
    terminal = _terminal(events) or {}
    dumped = json.dumps(events, ensure_ascii=False)
    return {
        "check": "local_provider_error_path",
        "passed": bool(
            terminal.get("event_type") == "run.failed"
            and terminal.get("status") == "failed"
            and terminal.get("error_code") == "PROVIDER_ERROR"
            and "message" not in terminal
            and SECRET_MARKER not in dumped
            and fake_key not in dumped
        ),
        "external_provider_calls": 0,
        "local_model_invocations": local_budget.calls,
        "local_stub_requests": FailingProviderStub.requests,
        "terminal_event": terminal.get("event_type"),
        "terminal_status": terminal.get("status"),
        "error_code": terminal.get("error_code"),
        "error_detail_leaked": SECRET_MARKER in dumped or fake_key in dumped,
        "duration_ms": round((time.monotonic() - started) * 1000),
    }


async def run_suite(args: argparse.Namespace) -> tuple[dict[str, Any], bool]:
    logging.disable(logging.CRITICAL)
    api_key = require_enabled()
    model = os.environ.get("AGENT_LLM_MODEL", "deepseek/deepseek-chat")
    max_calls = max(1, min(args.max_calls, 12))
    budget = CallBudget(max_calls=max_calls)
    checks: list[dict[str, Any]] = []

    checks.append(await check_tool_streaming_text(api_key, model, budget))
    checks.append(await check_structured_output(api_key, model, budget))
    checks.append(await check_timeout(api_key, model, budget))
    checks.append(await check_local_provider_error(api_key, model))
    evidence = {
        "suite": "dlv05_provider_spike",
        "provider": model.split("/", 1)[0],
        "model": model,
        "live_calls": budget.calls,
        "max_calls": max_calls,
        "usage_observed": budget.snapshot(),
        "estimated_cost_usd": estimate_cost_usd(model, budget.input_tokens, budget.output_tokens),
        "checks": checks,
        "passed": all(check["passed"] for check in checks),
    }
    return evidence, bool(evidence["passed"] and budget.calls <= max_calls)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--evidence-dir", type=Path, default=None)
    parser.add_argument("--max-calls", type=int, default=4)
    args = parser.parse_args()
    evidence, ok = asyncio.run(run_suite(args))
    if args.evidence_dir:
        args.evidence_dir.mkdir(parents=True, exist_ok=True)
        (args.evidence_dir / "provider-spike.json").write_text(
            json.dumps(evidence, indent=2, sort_keys=True) + "\n",
            encoding="utf-8",
        )
    print(
        f"provider_spike: model={evidence['model']} live_calls={evidence['live_calls']}/"
        f"{evidence['max_calls']} usage_in={evidence['usage_observed']['input_tokens']} "
        f"usage_out={evidence['usage_observed']['output_tokens']} "
        f"estimated_cost_usd={evidence['estimated_cost_usd']} key_present=true"
    )
    for check in evidence["checks"]:
        print(
            f"  check={check['check']} passed={check['passed']} "
            f"terminal={check.get('terminal_event')} status={check.get('terminal_status')} "
            f"error_code={check.get('error_code')} calls={check.get('model_calls', 0)}"
        )
    if not ok:
        print("FAILED: provider spike did not meet all pass conditions")
        return 1
    print("PASS: bounded provider spike passed")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
