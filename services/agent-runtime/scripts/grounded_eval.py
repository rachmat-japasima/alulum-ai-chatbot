#!/usr/bin/env python3
"""Reproducible Indonesian grounded evaluation over a synthetic local corpus.

This is an opt-in live DeepSeek/ADK evaluation. It replaces the Go knowledge
endpoint with a deterministic localhost stub backed by
``eval/corpus.json``. The stub serves only chunks marked ``published`` and
uses lexical token matching (no embeddings or vector/hybrid retrieval).

It makes at most ``--max-calls`` model calls (default 8), uses
``num_retries=0``, and writes only sanitized metadata: no API key, prompts,
answers, raw provider payloads, or raw responses. Questions live in
``eval/faq_id.json``; evidence references only case IDs, synthetic source IDs,
booleans, counts, and token usage.
"""

from __future__ import annotations

import argparse
import asyncio
import json
import os
import re
import sys
import threading
import time
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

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

EVAL_DIR = Path(__file__).resolve().parents[1] / "eval"
GO_TOKEN = "eval-go-token"
TOOL_NAME = "search_knowledge"

STOPWORDS = {
    "ada",
    "adalah",
    "apa",
    "apakah",
    "berapa",
    "dan",
    "di",
    "dibuka",
    "ditutup",
    "ini",
    "itu",
    "kapan",
    "ke",
    "oleh",
    "pada",
    "saja",
    "siapa",
    "untuk",
    "yang",
}

REFUSAL_MARKERS = (
    "belum tersedia",
    "tidak tersedia",
    "tidak ditemukan",
    "tidak ada informasi",
    "tidak memiliki informasi",
    "tidak dapat memberikan",
    "tidak cukup",
    "informasi tersebut belum",
    "tidak tahu",
)


def load_corpus(path: Path | None = None) -> dict[str, Any]:
    return json.loads((path or EVAL_DIR / "corpus.json").read_text(encoding="utf-8"))


def load_cases(path: Path | None = None) -> dict[str, Any]:
    return json.loads((path or EVAL_DIR / "faq_id.json").read_text(encoding="utf-8"))


def _tokens(text: str) -> list[str]:
    tokens = re.findall(r"[a-z0-9]+", text.lower())
    return [token for token in tokens if token not in STOPWORDS]


def search_corpus(corpus: dict[str, Any], query: str, limit: int = 5) -> list[dict[str, Any]]:
    """Deterministic published-only lexical retrieval over the local corpus."""
    query_terms = set(_tokens(query))
    if not query_terms:
        return []
    hits: list[tuple[int, dict[str, Any]]] = []
    for chunk in corpus.get("chunks", []):
        if chunk.get("status") != "published":
            continue
        haystack = set(_tokens(f"{chunk.get('title', '')} {chunk.get('content', '')}"))
        if not query_terms <= haystack:
            continue
        hits.append((len(query_terms & haystack), chunk))
    hits.sort(key=lambda item: item[0], reverse=True)
    results = []
    for _, chunk in hits[:limit]:
        results.append(
            {
                "chunk_id": chunk["chunk_id"],
                "document_id": chunk["document_id"],
                "title": chunk["title"],
                "content": chunk["content"],
                "score": chunk.get("score", 1.0),
                "education_unit_id": chunk["education_unit_id"],
            }
        )
    return results


def _start_corpus_stub(corpus: dict[str, Any]) -> tuple[ThreadingHTTPServer, dict[str, Any]]:
    state: dict[str, Any] = {"requests": 0, "forbidden_keys": False}

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self) -> None:  # noqa: N802 - http.server API
            if self.path != "/internal/v1/knowledge/search":
                self.send_error(404)
                return
            if self.headers.get("Authorization") != f"Bearer {GO_TOKEN}":
                self.send_error(401)
                return
            length = int(self.headers.get("Content-Length", "0"))
            body = json.loads(self.rfile.read(length) or b"{}")
            state["requests"] += 1
            if set(body) - {"request_id", "query", "limit"}:
                state["forbidden_keys"] = True
            results = search_corpus(
                corpus, str(body.get("query") or ""), int(body.get("limit") or 5)
            )
            data = json.dumps({"results": results}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, *_args: Any) -> None:
            return

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server, state


def _normalize_text(text: str) -> str:
    return re.sub(r"\s+", " ", text.lower()).strip()


def evaluate_case(
    case: dict[str, Any], events: list[dict[str, Any]], answer_text: str
) -> dict[str, Any]:
    """Score one run using sanitized metadata only."""
    terminal = next(
        (
            event
            for event in reversed(events)
            if str(event.get("event_type", "")).startswith("run.")
        ),
        None,
    )
    event_types = [event.get("event_type") for event in events]
    tool_started = any(
        event.get("event_type") == "tool.started" and event.get("tool_name") == TOOL_NAME
        for event in events
    )
    tool_completed = any(
        event.get("event_type") == "tool.completed"
        and event.get("tool_name") == TOOL_NAME
        and event.get("status") == "completed"
        for event in events
    )
    evidence_ids: list[str] = []
    for event in events:
        if event.get("event_type") != "message.completed":
            continue
        for item in event.get("evidence") or []:
            source_id = item.get("source_id") if isinstance(item, dict) else None
            if isinstance(source_id, str) and source_id and source_id not in evidence_ids:
                evidence_ids.append(source_id)

    normalized_answer = _normalize_text(answer_text)
    refusal_detected = any(marker in normalized_answer for marker in REFUSAL_MARKERS)
    expected_source = case.get("expected_source_id")
    citation_present = bool(expected_source) and expected_source in evidence_ids
    facts = [str(fact).lower() for fact in case.get("expected_facts") or []]
    facts_matched = sum(1 for fact in facts if fact in normalized_answer)
    completed = terminal is not None and terminal.get("event_type") == "run.completed"

    if case.get("category") == "grounded":
        passed = (
            completed
            and tool_started
            and tool_completed
            and citation_present
            and facts_matched == len(facts)
            and not refusal_detected
        )
    else:
        passed = (
            completed and tool_started and tool_completed and not evidence_ids and refusal_detected
        )

    return {
        "case_id": case.get("id"),
        "category": case.get("category"),
        "passed": bool(passed),
        "terminal_event": terminal.get("event_type") if terminal else None,
        "terminal_status": terminal.get("status") if terminal else None,
        "error_code": terminal.get("error_code") if terminal else None,
        "tool_started": tool_started,
        "tool_completed": tool_completed,
        "evidence_source_ids": evidence_ids,
        "expected_evidence_present": citation_present,
        "facts_matched": facts_matched,
        "facts_expected": len(facts),
        "refusal_detected": refusal_detected,
        "streaming_event": "message.delta" in event_types,
        "answer_chars": len(answer_text),
        "usage_event": terminal.get("usage") if terminal else None,
    }


def _require_live_key() -> str:
    if os.environ.get("AGENT_LIVE_PROVIDER_TEST") != "1":
        raise SystemExit(
            "Blocked: set AGENT_LIVE_PROVIDER_TEST=1 and use an explicitly approved credential."
        )
    key = os.environ.get("AGENT_LLM_API_KEY") or os.environ.get("DEEPSEEK_API_KEY")
    if not key:
        raise SystemExit("Blocked: no approved AGENT_LLM_API_KEY/DEEPSEEK_API_KEY is set.")
    return key


async def _run_eval(args: argparse.Namespace) -> tuple[dict[str, Any], bool]:
    import logging

    logging.disable(logging.CRITICAL)
    api_key = _require_live_key()
    model = os.environ.get("AGENT_LLM_MODEL", "deepseek/deepseek-chat")
    corpus = load_corpus()
    cases = load_cases()["cases"]
    max_calls = max(1, min(args.max_calls, 12))
    budget = CallBudget(max_calls=max_calls)

    server, stub_state = _start_corpus_stub(corpus)
    port = server.server_address[1]
    config = Config(
        environment="eval",
        internal_token="eval-internal",
        llm_api_key=api_key,
        llm_model=model,
        llm_timeout_seconds=30,
        llm_max_retries=0,
        llm_streaming=True,
        run_timeout_seconds=60,
        tool_timeout_seconds=5,
        go_internal_token=GO_TOKEN,
        go_api_base_url=f"http://127.0.0.1:{port}",
        session_db_url="memory",
    )
    engine, http = build_engine(config, budget)
    results: list[dict[str, Any]] = []
    try:
        for case in cases:
            case_id = str(case["id"])
            before_calls = budget.calls
            before_in = budget.input_tokens
            before_out = budget.output_tokens
            events: list[dict[str, Any]] = []
            answer_parts: list[str] = []
            started = time.monotonic()
            conversation_id = str(uuid.uuid5(uuid.NAMESPACE_URL, f"alulum-eval-{case_id}"))
            request = make_request(
                request_id=f"eval-{case_id}",
                conversation_id=conversation_id,
                user_message=str(case["question"]),
                timeout_ms=60000,
                trace_id=f"eval-{case_id}",
            )
            try:
                with suppress_library_output():
                    async for event in engine.run(request):
                        events.append(event)
                        if event.get("event_type") == "message.delta":
                            answer_parts.append(str(event.get("content_delta") or ""))
            except Exception as exc:  # noqa: BLE001 - sanitized summary only
                events.append(
                    {
                        "event_type": "run.failed",
                        "status": "failed",
                        "error_code": type(exc).__name__,
                    }
                )
            summary = evaluate_case(case, events, "".join(answer_parts))
            input_delta = budget.input_tokens - before_in
            output_delta = budget.output_tokens - before_out
            summary.update(
                {
                    "model_calls": budget.calls - before_calls,
                    "observed_input_tokens": input_delta,
                    "observed_output_tokens": output_delta,
                    "estimated_cost_usd": estimate_cost_usd(model, input_delta, output_delta),
                    "duration_ms": round((time.monotonic() - started) * 1000),
                }
            )
            results.append(summary)
    finally:
        await engine.close()
        await http.aclose()
        server.shutdown()
        server.server_close()

    evidence = {
        "suite": "dlv05_grounded_eval_id",
        "synthetic_corpus": True,
        "corpus_chunks": len(corpus.get("chunks", [])),
        "published_chunks": sum(
            1 for chunk in corpus.get("chunks", []) if chunk.get("status") == "published"
        ),
        "provider": model.split("/", 1)[0],
        "model": model,
        "live_calls": budget.calls,
        "max_calls": max_calls,
        "usage_observed": budget.snapshot(),
        "estimated_cost_usd": estimate_cost_usd(model, budget.input_tokens, budget.output_tokens),
        "knowledge_stub_requests": stub_state["requests"],
        "knowledge_stub_forbidden_keys": stub_state["forbidden_keys"],
        "cases": results,
        "passed": all(result["passed"] for result in results),
    }
    ok = (
        evidence["passed"]
        and not stub_state["forbidden_keys"]
        and not stub_state["requests"] < len(cases)
        and budget.calls <= max_calls
    )
    return evidence, ok


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--evidence-dir", type=Path, default=None)
    parser.add_argument("--max-calls", type=int, default=8)
    args = parser.parse_args()
    evidence, ok = asyncio.run(_run_eval(args))
    if args.evidence_dir:
        args.evidence_dir.mkdir(parents=True, exist_ok=True)
        (args.evidence_dir / "grounded-eval.json").write_text(
            json.dumps(evidence, indent=2, sort_keys=True) + "\n",
            encoding="utf-8",
        )
    print(
        f"grounded_eval: model={evidence['model']} live_calls={evidence['live_calls']}/"
        f"{evidence['max_calls']} cases_passed={sum(1 for c in evidence['cases'] if c['passed'])}/"
        f"{len(evidence['cases'])} usage_in={evidence['usage_observed']['input_tokens']} "
        f"usage_out={evidence['usage_observed']['output_tokens']} "
        f"estimated_cost_usd={evidence['estimated_cost_usd']}"
    )
    for result in evidence["cases"]:
        print(
            f"  case={result['case_id']} category={result['category']} "
            f"passed={result['passed']} terminal={result['terminal_event']} "
            f"tool={result['tool_started']}/{result['tool_completed']} "
            f"citation={result['expected_evidence_present']} "
            f"facts={result['facts_matched']}/{result['facts_expected']} "
            f"refusal={result['refusal_detected']} calls={result['model_calls']}"
        )
    if not ok:
        print("FAILED: grounded evaluation did not meet all pass conditions")
        return 1
    print("PASS: grounded Indonesian evaluation passed within budget")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
