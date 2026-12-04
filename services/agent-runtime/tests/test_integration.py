"""End-to-end runtime tests through HTTP with the real engine.

The ADK runner is scripted, so no provider credential or network call is used.
The request/event shapes follow canonical contract v1.1.
"""

import asyncio
import json
import os
import uuid
from pathlib import Path

import pytest
from fastapi.testclient import TestClient
from google.adk.events import Event
from google.genai import types

from runtime.engine import AgentEngine
from runtime.server import create_app

CONVERSATION_ID = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"


def rid(name: str) -> str:
    return str(uuid.uuid5(uuid.NAMESPACE_URL, name))


UNIT_ID = "9b1d2c3e-4f5a-6b7c-8d9e-0f1a2b3c4d5e"
HEADERS = {
    "Authorization": "Bearer test-internal-token",
    "Idempotency-Key": rid("request-integration-1"),
}
EVENT_KEYS = {
    "contract_version",
    "run_id",
    "event_type",
    "agent_id",
    "status",
    "timestamp",
    "content_delta",
    "structured",
    "tool_name",
    "session_id",
    "evidence",
    "usage",
    "error_code",
}
STATUSES = {
    "pending",
    "running",
    "streaming",
    "completed",
    "failed",
    "cancelled",
    "timed_out",
}
TERMINAL = {"run.completed", "run.failed", "run.cancelled"}


def payload(**overrides):
    body = {
        "contract_version": "1.1",
        "request_id": rid("request-integration-1"),
        "trace_id": "trace-integration-1",
        "conversation_id": CONVERSATION_ID,
        "channel": "web",
        "user_message": "Apa syarat PPDB SD?",
        "locale": "id-ID",
        "context": {"user_id": "user-1"},
        "validated_scope": {"type": "unit", "education_unit_ids": [UNIT_ID]},
        "allowed_tools": ["search_knowledge"],
        "response_mode": "stream",
        "timeout_ms": 60000,
    }
    body.update(overrides)
    return body


def parsed_events(response):
    data_lines = [
        line.removeprefix("data: ")
        for line in response.text.splitlines()
        if line.startswith("data: ")
    ]
    return [json.loads(line) for line in data_lines]


class ScriptedRunner:
    def __init__(self, events, *, delay=0.0):
        self.events = events
        self.delay = delay
        self.kwargs = None

    async def run_async(self, **kwargs):
        self.kwargs = kwargs
        if self.delay:
            await asyncio.sleep(self.delay)
        for event in self.events:
            yield event


class ExplodingRunner:
    async def run_async(self, **kwargs):
        yield Event(author="customer_service_agent")
        raise RuntimeError("raw provider secret")


def scripted_events():
    return [
        Event(
            author="customer_service_agent",
            content=types.Content(
                role="model", parts=[types.Part(text="HIDDEN CHAIN OF THOUGHT", thought=True)]
            ),
        ),
        Event(
            author="customer_service_agent",
            content=types.Content(
                role="model",
                parts=[
                    types.Part(
                        function_call=types.FunctionCall(name="search_knowledge", id="call-1")
                    )
                ],
            ),
        ),
        Event(
            author="customer_service_agent",
            content=types.Content(
                role="model",
                parts=[
                    types.Part(
                        function_response=types.FunctionResponse(
                            name="search_knowledge",
                            id="call-1",
                            response={
                                "status": "ok",
                                "results": [
                                    {
                                        "chunk_id": "chunk-1",
                                        "document_id": "doc-1",
                                        "title": "Syarat PPDB SD",
                                        "content": "RAW TOOL PAYLOAD",
                                    }
                                ],
                            },
                        )
                    )
                ],
            ),
        ),
        Event(
            author="customer_service_agent",
            content=types.Content(
                role="model", parts=[types.Part(text="Syarat PPDB SD adalah ...")]
            ),
            partial=True,
            turn_complete=True,
            usage_metadata=types.GenerateContentResponseUsageMetadata(
                prompt_token_count=10,
                candidates_token_count=5,
                total_token_count=15,
            ),
        ),
    ]


def make_client(config, runner):
    engine = AgentEngine(config, runner=runner)
    return TestClient(create_app(config, engine))


def test_go_request_lifecycle_emits_canonical_events(config):
    runner = ScriptedRunner(scripted_events())
    with make_client(config, runner) as client:
        response = client.post("/internal/v1/runs", json=payload(), headers=HEADERS)

    assert response.status_code == 200
    assert response.headers["content-type"].startswith("text/event-stream")
    events = parsed_events(response)

    assert events[0]["event_type"] == "run.started"
    assert events[0]["session_id"] == CONVERSATION_ID
    assert events[-1]["event_type"] == "run.completed"
    assert sum(event["event_type"] in TERMINAL for event in events) == 1
    assert all(event["event_type"] not in TERMINAL for event in events[:-1])
    assert all(set(event) <= EVENT_KEYS for event in events)
    assert all(event["contract_version"] == "1.1" for event in events)
    assert all(event["status"] in STATUSES for event in events)

    tool_started = next(event for event in events if event["event_type"] == "tool.started")
    assert tool_started["tool_name"] == "search_knowledge"
    assert tool_started["status"] == "running"

    completed = next(event for event in events if event["event_type"] == "message.completed")
    assert completed["evidence"] == [
        {
            "source_id": "chunk-1",
            "document_title": "Syarat PPDB SD",
            "reference": "doc-1",
        }
    ]
    assert "RAW TOOL PAYLOAD" not in response.text
    assert "HIDDEN CHAIN OF THOUGHT" not in response.text

    assert runner.kwargs["session_id"] == CONVERSATION_ID
    assert runner.kwargs["state_delta"]["request_id"] == rid("request-integration-1")
    assert runner.kwargs["state_delta"]["validated_scope"] == {
        "type": "unit",
        "education_unit_ids": [UNIT_ID],
    }


def test_service_token_is_required(config):
    with make_client(config, ScriptedRunner([])) as client:
        response = client.post("/internal/v1/runs", json=payload())

    assert response.status_code == 401
    assert response.json()["error"]["code"] == "UNAUTHORIZED"


def test_invalid_contract_request_is_rejected(config):
    with make_client(config, ScriptedRunner([])) as client:
        response = client.post(
            "/internal/v1/runs",
            json=payload(contract_version="1.0"),
            headers=HEADERS,
        )

    assert response.status_code == 422
    assert response.json()["error"]["code"] == "INVALID_REQUEST"


def test_duplicate_request_id_does_not_execute_twice(config):
    with make_client(config, ScriptedRunner(scripted_events())) as client:
        first = client.post("/internal/v1/runs", json=payload(), headers=HEADERS)
        second = client.post("/internal/v1/runs", json=payload(), headers=HEADERS)

    assert first.status_code == 200
    assert second.status_code == 409
    assert second.json()["error"]["code"] == "RUN_CONFLICT"


def test_timeout_budget_produces_timed_out_terminal_event(config):
    runner = ScriptedRunner(scripted_events(), delay=1)
    with make_client(config, runner) as client:
        response = client.post(
            "/internal/v1/runs",
            json=payload(request_id=rid("request-timeout"), timeout_ms=10),
            headers={**HEADERS, "Idempotency-Key": rid("request-timeout")},
        )

    events = parsed_events(response)
    assert events[-1]["event_type"] == "run.failed"
    assert events[-1]["status"] == "timed_out"
    assert events[-1]["error_code"] == "TIMEOUT"


def test_provider_failure_is_sanitized(config):
    with make_client(config, ExplodingRunner()) as client:
        response = client.post(
            "/internal/v1/runs",
            json=payload(request_id=rid("request-failure")),
            headers={**HEADERS, "Idempotency-Key": rid("request-failure")},
        )

    events = parsed_events(response)
    assert events[-1]["event_type"] == "run.failed"
    assert events[-1]["error_code"] == "PROVIDER_ERROR"
    assert "raw provider secret" not in response.text
    assert "message" not in events[-1]


def _canonical_contracts_dir() -> Path:
    configured = os.environ.get("AGENT_CONTRACTS_DIR")
    if configured:
        return Path(configured)
    return Path(__file__).resolve().parents[3] / "packages" / "contracts"


def _contract_schemas_required() -> bool:
    return os.environ.get("AGENT_REQUIRE_CONTRACT_SCHEMAS", "").lower() in {
        "1",
        "true",
        "yes",
        "on",
    }


@pytest.mark.skipif(
    not (_canonical_contracts_dir() / "events" / "agent-runtime.event.v1.schema.json").exists()
    and not _contract_schemas_required(),
    reason="canonical v1.1 schemas are not present in this worktree",
)
def test_events_and_request_match_canonical_schemas(config):
    contracts = _canonical_contracts_dir()
    if _contract_schemas_required():
        for relative in (
            "events/agent-runtime.event.v1.schema.json",
            "events/agent-runtime.request.v1.schema.json",
            "schemas/error-response.v1.schema.json",
        ):
            assert (contracts / relative).is_file(), f"required contract schema missing: {relative}"
    jsonschema = pytest.importorskip("jsonschema")
    request_schema = json.loads(
        (contracts / "events" / "agent-runtime.request.v1.schema.json").read_text()
    )
    event_schema = json.loads(
        (contracts / "events" / "agent-runtime.event.v1.schema.json").read_text()
    )
    error_schema = json.loads((contracts / "schemas" / "error-response.v1.schema.json").read_text())
    jsonschema.validate(payload(), request_schema)

    with make_client(config, ScriptedRunner(scripted_events())) as client:
        response = client.post("/internal/v1/runs", json=payload(), headers=HEADERS)
        error = client.post(
            "/internal/v1/runs",
            json=payload(contract_version="1.0"),
            headers={**HEADERS, "Idempotency-Key": "request-invalid"},
        )

    jsonschema.validate(error.json(), error_schema)
    for event in parsed_events(response):
        jsonschema.validate(event, event_schema)
