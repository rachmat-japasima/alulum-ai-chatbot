import asyncio
import json
import os
import uuid
from pathlib import Path

import httpx
import pytest
from google.adk.events import Event
from google.genai import types

from runtime.engine import AgentEngine
from runtime.server import RunRequest, create_app

CONVERSATION = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"
UNIT = "9b1d2c3e-4f5a-6b7c-8d9e-0f1a2b3c4d5e"
AUTH = {"Authorization": "Bearer test-internal-token"}


def rid(name: str) -> str:
    return str(uuid.uuid5(uuid.NAMESPACE_URL, name))


def payload(request_id, **overrides):
    body = {
        "contract_version": "1.1",
        "request_id": request_id,
        "trace_id": "trace-control",
        "conversation_id": CONVERSATION,
        "channel": "web",
        "user_message": "Apa syarat PPDB SD?",
        "locale": "id-ID",
        "context": {},
        "validated_scope": {"type": "unit", "education_unit_ids": [UNIT]},
        "allowed_tools": ["search_knowledge"],
        "response_mode": "stream",
        "timeout_ms": 60000,
    }
    body.update(overrides)
    return body


class BarrierRunner:
    """Deterministic runner: waits for release or the cancellation signal."""

    def __init__(self) -> None:
        self.started = asyncio.Event()
        self.release = asyncio.Event()
        self.calls = 0

    async def run_async(self, **kwargs):
        self.calls += 1
        self.started.set()
        abort = kwargs.get("abort_signal")
        waiters = [asyncio.create_task(self.release.wait())]
        if abort is not None:
            waiters.append(asyncio.create_task(abort.wait()))
        _done, pending = await asyncio.wait(waiters, return_when=asyncio.FIRST_COMPLETED)
        for waiter in pending:
            waiter.cancel()
        yield Event(
            author="customer_service_agent",
            content=types.Content(role="model", parts=[types.Part(text="partial answer")]),
            partial=True,
        )
        yield Event(
            author="customer_service_agent",
            content=types.Content(role="model", parts=[types.Part(text="")]),
            turn_complete=True,
            usage_metadata=types.GenerateContentResponseUsageMetadata(
                prompt_token_count=1, candidates_token_count=1, total_token_count=2
            ),
        )


def make_app(config, runner):
    engine = AgentEngine(config, runner=runner)
    return create_app(config, engine)


def client_for(app):
    return httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://testserver")


async def test_status_requires_auth_and_unknown_is_404(config):
    app = make_app(config, BarrierRunner())
    async with client_for(app) as client:
        no_auth = await client.get(f"/internal/v1/runs/{rid('x')}")
        unknown = await client.get(f"/internal/v1/runs/{rid('x')}", headers=AUTH)
        cancel_no_auth = await client.post(f"/internal/v1/runs/{rid('x')}/cancel")

    assert no_auth.status_code == 401
    assert cancel_no_auth.status_code == 401
    assert unknown.status_code == 404
    assert unknown.json()["error"]["code"] == "RUN_NOT_FOUND"


async def test_completed_run_status_and_terminal_result(config):
    runner = BarrierRunner()
    runner.release.set()
    app = make_app(config, runner)
    async with client_for(app) as client:
        response = await client.post(
            "/internal/v1/runs", json=payload(rid("completed")), headers=AUTH
        )
        assert response.status_code == 200
        status = await client.get(f"/internal/v1/runs/{rid('completed')}", headers=AUTH)

    snapshot = status.json()
    assert snapshot["control_version"] == "1"
    assert snapshot["request_id"] == rid("completed")
    assert snapshot["session_id"] == CONVERSATION
    assert snapshot["status"] == "completed"
    assert snapshot["cancel_requested"] is False
    assert snapshot["terminal_result"]["content"] == "partial answer"
    assert snapshot["terminal_result"]["error_code"] is None


async def test_cancel_before_admission_tombstone_blocks_late_request(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    async with client_for(app) as client:
        tombstone = await client.post(f"/internal/v1/runs/{rid('late')}/cancel", headers=AUTH)
        late = await client.post("/internal/v1/runs", json=payload(rid("late")), headers=AUTH)
        status = await client.get(f"/internal/v1/runs/{rid('late')}", headers=AUTH)

    assert tombstone.status_code == 200
    assert tombstone.json()["status"] == "cancelled"
    assert tombstone.json()["terminal_result"]["error_code"] == "ABANDONED_BEFORE_START"
    assert late.status_code == 409
    assert late.json()["error"]["code"] == "RUN_CONFLICT"
    assert late.json()["error"]["details"]["status"] == "cancelled"
    assert status.json()["terminal_result"]["error_code"] == "ABANDONED_BEFORE_START"
    assert runner.calls == 0


async def test_duplicate_admission_does_not_start_second_execution(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    async with client_for(app) as client:
        first_task = asyncio.create_task(
            client.post("/internal/v1/runs", json=payload(rid("dup")), headers=AUTH)
        )
        await asyncio.wait_for(runner.started.wait(), timeout=2)
        duplicate = await client.post("/internal/v1/runs", json=payload(rid("dup")), headers=AUTH)
        runner.release.set()
        first = await first_task

    assert first.status_code == 200
    assert duplicate.status_code == 409
    assert duplicate.json()["error"]["code"] == "RUN_CONFLICT"
    assert duplicate.json()["error"]["details"]["request_id"] == rid("dup")
    assert runner.calls == 1


async def test_cancel_during_active_execution_is_idempotent_and_keeps_partial(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    async with client_for(app) as client:
        first_task = asyncio.create_task(
            client.post("/internal/v1/runs", json=payload(rid("cancel")), headers=AUTH)
        )
        await asyncio.wait_for(runner.started.wait(), timeout=2)

        first_cancel = await client.post(f"/internal/v1/runs/{rid('cancel')}/cancel", headers=AUTH)
        second_cancel = await client.post(f"/internal/v1/runs/{rid('cancel')}/cancel", headers=AUTH)
        stream = await first_task
        final_cancel = await client.post(f"/internal/v1/runs/{rid('cancel')}/cancel", headers=AUTH)
        status = await client.get(f"/internal/v1/runs/{rid('cancel')}", headers=AUTH)

    assert first_cancel.status_code == 202
    assert first_cancel.json()["status"] == "cancelling"
    assert second_cancel.status_code in {200, 202}
    assert "event: run.cancelled" in stream.text
    assert final_cancel.status_code == 200
    snapshot = status.json()
    assert snapshot["status"] == "cancelled"
    assert snapshot["terminal_result"]["error_code"] == "CANCELLED"
    assert snapshot["terminal_result"]["content"] == "partial answer"


class DisconnectRequest:
    def __init__(self) -> None:
        self.calls = 0

    async def is_disconnected(self) -> bool:
        self.calls += 1
        return self.calls > 1


async def test_go_disconnect_does_not_cancel_execution(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    supervisor = app.state.supervisor
    request = RunRequest.model_validate(payload(rid("disconnect")))
    admission = supervisor.admit(request)
    assert admission.queue is not None

    fake_request = DisconnectRequest()
    seen = []
    async for chunk in supervisor.stream(admission.queue, request, fake_request, 0.05):
        seen.append(chunk)
        break

    runner.release.set()
    await asyncio.wait_for(supervisor.wait(rid("disconnect")), timeout=2)
    record = app.state.registry.get(rid("disconnect"))
    async with client_for(app) as client:
        status = await client.get(f"/internal/v1/runs/{rid('disconnect')}", headers=AUTH)

    assert seen
    assert record is not None
    assert record.status == "completed"
    assert record.content == "partial answer"
    assert status.status_code == 200
    assert status.json()["status"] == "completed"
    assert status.json()["terminal_result"]["content"] == "partial answer"


class ConnectedRequest:
    async def is_disconnected(self) -> bool:
        return False


class AlwaysDisconnected:
    async def is_disconnected(self) -> bool:
        return True


class ManyEventRunner:
    def __init__(self) -> None:
        self.started = asyncio.Event()
        self.release = asyncio.Event()

    async def run_async(self, **kwargs):
        self.started.set()
        await self.release.wait()
        for index in range(102):
            yield Event(
                author="customer_service_agent",
                content=types.Content(role="model", parts=[types.Part(text=f"d{index} ")]),
                partial=True,
            )
        yield Event(
            author="customer_service_agent",
            content=types.Content(role="model", parts=[types.Part(text="")]),
            turn_complete=True,
        )


def parsed_sse(text):
    return [
        json.loads(line.removeprefix("data: "))
        for line in text.splitlines()
        if line.startswith("data: ")
    ]


async def test_cancel_before_supervisor_claim_still_starts_with_run_started(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    supervisor = app.state.supervisor
    request = RunRequest.model_validate(payload(rid("preclaim")))
    admission = supervisor.admit(request)
    assert admission.queue is not None

    supervisor.cancel(rid("preclaim"))
    chunks = []
    async for chunk in supervisor.stream(admission.queue, request, ConnectedRequest(), 0.05):
        chunks.append(chunk)

    events = parsed_sse("".join(chunks))
    assert events[0]["event_type"] == "run.started"
    assert events[0]["session_id"] == CONVERSATION
    assert events[-1]["event_type"] == "run.cancelled"


async def test_graceful_shutdown_marks_active_run_interrupted(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    supervisor = app.state.supervisor
    request = RunRequest.model_validate(payload(rid("shutdown")))
    supervisor.admit(request)
    await asyncio.wait_for(runner.started.wait(), timeout=2)

    await supervisor.shutdown()
    record = app.state.registry.get(rid("shutdown"))

    assert record is not None
    assert record.status == "interrupted"
    assert record.error_code == "RUNTIME_INTERRUPTED"


async def test_disconnect_releases_detached_stream_bookkeeping(config):
    runner = ManyEventRunner()
    app = make_app(config, runner)
    supervisor = app.state.supervisor
    request = RunRequest.model_validate(payload(rid("detach")))
    admission = supervisor.admit(request)
    assert admission.queue is not None
    await asyncio.wait_for(runner.started.wait(), timeout=2)

    async for _chunk in supervisor.stream(admission.queue, request, AlwaysDisconnected(), 0.01):
        pass

    runner.release.set()
    await asyncio.wait_for(supervisor.wait(rid("detach")), timeout=2)
    record = app.state.registry.get(rid("detach"))

    assert record is not None
    assert record.status == "completed"
    assert supervisor._queues == {}
    assert supervisor._tasks == {}
    assert supervisor._aborts == {}
    assert supervisor._done == {}
    assert supervisor._detached == set()


async def test_control_snapshots_match_go_schema_when_available(config):
    schema_path = os.environ.get("AGENT_CONTROL_SCHEMA")
    required = os.environ.get("AGENT_REQUIRE_CONTRACT_SCHEMAS", "").lower() in {
        "1",
        "true",
        "yes",
        "on",
    }
    if not schema_path and required:
        pytest.fail("AGENT_CONTROL_SCHEMA is required but was not configured")
    if schema_path and not Path(schema_path).is_file() and required:
        pytest.fail(f"AGENT_CONTROL_SCHEMA does not exist: {schema_path}")
    if not schema_path or not Path(schema_path).exists():
        pytest.skip("AGENT_CONTROL_SCHEMA is not set")
    jsonschema = pytest.importorskip("jsonschema")
    schema = json.loads(Path(schema_path).read_text())

    runner = BarrierRunner()
    runner.release.set()
    app = make_app(config, runner)
    async with client_for(app) as client:
        completed = await client.post(
            "/internal/v1/runs", json=payload(rid("schema-complete")), headers=AUTH
        )
        completed_status = await client.get(
            f"/internal/v1/runs/{rid('schema-complete')}", headers=AUTH
        )
        tombstone = await client.post(
            f"/internal/v1/runs/{rid('schema-tombstone')}/cancel", headers=AUTH
        )

    assert completed.status_code == 200
    jsonschema.validate(completed_status.json(), schema)
    jsonschema.validate(tombstone.json(), schema)


async def test_idempotency_key_header_contract(config):
    runner = CountingQuickRunner()
    app = make_app(config, runner)
    async with client_for(app) as client:
        missing = await client.post(
            "/internal/v1/runs", json=payload(rid("header-missing")), headers=AUTH
        )
        empty = await client.post(
            "/internal/v1/runs",
            json=payload(rid("header-empty")),
            headers={**AUTH, "Idempotency-Key": ""},
        )
        mismatch = await client.post(
            "/internal/v1/runs",
            json=payload(rid("header-mismatch")),
            headers={**AUTH, "Idempotency-Key": "other"},
        )
        missing_cancel = await client.post(
            f"/internal/v1/runs/{rid('header-unknown')}/cancel", headers=AUTH
        )
        empty_cancel = await client.post(
            f"/internal/v1/runs/{rid('header-unknown')}/cancel",
            headers={**AUTH, "Idempotency-Key": ""},
        )
        mismatch_cancel = await client.post(
            f"/internal/v1/runs/{rid('header-unknown')}/cancel",
            headers={**AUTH, "Idempotency-Key": "other"},
        )
        first_cancel = await client.post(
            f"/internal/v1/runs/{rid('header-unknown')}/cancel",
            headers={**AUTH, "Idempotency-Key": rid("header-unknown")},
        )
        repeated_cancel = await client.post(
            f"/internal/v1/runs/{rid('header-unknown')}/cancel",
            headers={**AUTH, "Idempotency-Key": rid("header-unknown")},
        )

    assert missing.status_code == 200
    assert empty.status_code == 400
    assert mismatch.status_code == 400
    assert missing_cancel.status_code == 200
    assert empty_cancel.status_code == 400
    assert mismatch_cancel.status_code == 400
    assert first_cancel.status_code == 200
    assert repeated_cancel.status_code == 200
    assert repeated_cancel.json()["status"] == "cancelled"


async def test_same_key_conflicting_payload_does_not_execute_twice(config):
    runner = CountingQuickRunner()
    app = make_app(config, runner)
    async with client_for(app) as client:
        first = await client.post(
            "/internal/v1/runs",
            json=payload(rid("conflict"), user_message="first payload"),
            headers={**AUTH, "Idempotency-Key": rid("conflict")},
        )
        second = await client.post(
            "/internal/v1/runs",
            json=payload(rid("conflict"), user_message="different payload"),
            headers={**AUTH, "Idempotency-Key": rid("conflict")},
        )

    assert first.status_code == 200
    assert second.status_code == 409
    assert second.json()["error"]["code"] == "RUN_CONFLICT"
    assert runner.calls == 1


async def test_distinct_keys_and_request_ids_execute_separately(config):
    runner = CountingQuickRunner()
    app = make_app(config, runner)
    async with client_for(app) as client:
        first = await client.post(
            "/internal/v1/runs",
            json=payload(rid("distinct-1")),
            headers={**AUTH, "Idempotency-Key": rid("distinct-1")},
        )
        second = await client.post(
            "/internal/v1/runs",
            json=payload(rid("distinct-2")),
            headers={**AUTH, "Idempotency-Key": rid("distinct-2")},
        )

    assert first.status_code == 200
    assert second.status_code == 200
    assert runner.calls == 2


async def test_malformed_control_request_id_returns_400(config):
    runner = CountingQuickRunner()
    app = make_app(config, runner)
    valid_uuid = str(uuid.uuid4())
    malformed_paths = [
        "req-non-uuid-e2",
        "123",
        "%20",
        valid_uuid[:-1],
        valid_uuid + "0",
        valid_uuid.replace("-", "_"),
        "gggggggg-gggg-gggg-gggg-gggggggggggg",
        "AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA",
        "x" * 129,
    ]
    async with client_for(app) as client:
        for invalid in malformed_paths:
            status = await client.get(f"/internal/v1/runs/{invalid}", headers=AUTH)
            cancel = await client.post(f"/internal/v1/runs/{invalid}/cancel", headers=AUTH)
            assert status.status_code == 400, (invalid, status.text)
            assert cancel.status_code == 400, (invalid, cancel.text)

        missing_body = payload("placeholder")
        missing_body.pop("request_id")
        missing = await client.post("/internal/v1/runs", json=missing_body, headers=AUTH)
        empty = await client.post(
            "/internal/v1/runs", json=payload("", user_message="empty id"), headers=AUTH
        )
        valid_status = await client.get(f"/internal/v1/runs/{valid_uuid}", headers=AUTH)
        valid_cancel = await client.post(f"/internal/v1/runs/{valid_uuid}/cancel", headers=AUTH)

    assert missing.status_code == 400
    assert empty.status_code == 400
    assert valid_status.status_code == 404
    assert valid_status.json()["error"]["code"] == "RUN_NOT_FOUND"
    assert valid_cancel.status_code == 200
    assert valid_cancel.json()["status"] == "cancelled"
    assert runner.calls == 0
    for invalid in malformed_paths:
        assert app.state.registry.get(invalid) is None


async def test_valid_uuid_cancel_flow(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    request_id = str(uuid.uuid4())
    async with client_for(app) as client:
        first_task = asyncio.create_task(
            client.post(
                "/internal/v1/runs",
                json=payload(request_id),
                headers={**AUTH, "Idempotency-Key": request_id},
            )
        )
        await asyncio.wait_for(runner.started.wait(), timeout=2)
        cancel = await client.post(
            f"/internal/v1/runs/{request_id}/cancel",
            headers={**AUTH, "Idempotency-Key": request_id},
        )
        stream = await first_task
        status = await client.get(f"/internal/v1/runs/{request_id}", headers=AUTH)

    assert cancel.status_code == 202
    assert "event: run.cancelled" in stream.text
    assert status.status_code == 200
    assert status.json()["status"] == "cancelled"


async def test_shutdown_after_cancel_requested_is_interrupted(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    supervisor = app.state.supervisor
    request = RunRequest.model_validate(payload(rid("shutdown-cancel")))
    supervisor.admit(request)
    await asyncio.wait_for(runner.started.wait(), timeout=2)
    _record, status_code = supervisor.cancel(rid("shutdown-cancel"))
    assert status_code == 202

    await supervisor.shutdown()
    record = app.state.registry.get(rid("shutdown-cancel"))

    assert record is not None
    assert record.status == "interrupted"
    assert record.error_code == "RUNTIME_INTERRUPTED"


async def test_shutdown_after_terminal_state_does_not_mutate(config):
    runner = BarrierRunner()
    runner.release.set()
    app = make_app(config, runner)
    async with client_for(app) as client:
        response = await client.post(
            "/internal/v1/runs", json=payload(rid("shutdown-terminal")), headers=AUTH
        )
        assert response.status_code == 200
        await app.state.supervisor.shutdown()
        status = await client.get(f"/internal/v1/runs/{rid('shutdown-terminal')}", headers=AUTH)

    assert status.json()["status"] == "completed"
    assert status.json()["terminal_result"]["content"] == "partial answer"


class CountingQuickRunner:
    def __init__(self) -> None:
        self.calls = 0

    async def run_async(self, **kwargs):
        self.calls += 1
        yield Event(
            author="customer_service_agent",
            content=types.Content(role="model", parts=[types.Part(text="quick")]),
            partial=True,
        )
        yield Event(
            author="customer_service_agent",
            content=types.Content(role="model", parts=[types.Part(text="")]),
            turn_complete=True,
        )


async def test_repeated_disconnects_do_not_leak_or_duplicate(config):
    runner = CountingQuickRunner()
    app = make_app(config, runner)
    supervisor = app.state.supervisor

    for index in range(3):
        request_id = rid(f"cycle-{index}")
        request = RunRequest.model_validate(payload(request_id))
        admission = supervisor.admit(request)
        assert admission.queue is not None
        async for _chunk in supervisor.stream(admission.queue, request, AlwaysDisconnected(), 0.01):
            pass
        await asyncio.wait_for(supervisor.wait(request_id), timeout=2)
        record = app.state.registry.get(request_id)
        assert record is not None
        assert record.status == "completed"
        assert supervisor._queues == {}
        assert supervisor._tasks == {}
        assert supervisor._aborts == {}
        assert supervisor._done == {}
        assert supervisor._detached == set()

    duplicate_request = RunRequest.model_validate(payload(rid("cycle-0")))
    duplicate = supervisor.admit(duplicate_request)

    assert duplicate.created is False
    assert runner.calls == 3
