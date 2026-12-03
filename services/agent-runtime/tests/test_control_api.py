import asyncio

import httpx
from google.adk.events import Event
from google.genai import types

from runtime.engine import AgentEngine
from runtime.server import RunRequest, create_app

CONVERSATION = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"
UNIT = "9b1d2c3e-4f5a-6b7c-8d9e-0f1a2b3c4d5e"
AUTH = {"Authorization": "Bearer test-internal-token"}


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
        no_auth = await client.get("/internal/v1/runs/req-x")
        unknown = await client.get("/internal/v1/runs/req-x", headers=AUTH)
        cancel_no_auth = await client.post("/internal/v1/runs/req-x/cancel")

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
            "/internal/v1/runs", json=payload("req-completed"), headers=AUTH
        )
        assert response.status_code == 200
        status = await client.get("/internal/v1/runs/req-completed", headers=AUTH)

    snapshot = status.json()
    assert snapshot["control_version"] == "1"
    assert snapshot["request_id"] == "req-completed"
    assert snapshot["session_id"] == CONVERSATION
    assert snapshot["status"] == "completed"
    assert snapshot["cancel_requested"] is False
    assert snapshot["terminal_result"]["content"] == "partial answer"
    assert snapshot["terminal_result"]["error_code"] is None


async def test_cancel_before_admission_tombstone_blocks_late_request(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    async with client_for(app) as client:
        tombstone = await client.post("/internal/v1/runs/req-late/cancel", headers=AUTH)
        late = await client.post("/internal/v1/runs", json=payload("req-late"), headers=AUTH)
        status = await client.get("/internal/v1/runs/req-late", headers=AUTH)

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
            client.post("/internal/v1/runs", json=payload("req-dup"), headers=AUTH)
        )
        await asyncio.wait_for(runner.started.wait(), timeout=2)
        duplicate = await client.post("/internal/v1/runs", json=payload("req-dup"), headers=AUTH)
        runner.release.set()
        first = await first_task

    assert first.status_code == 200
    assert duplicate.status_code == 409
    assert duplicate.json()["error"]["code"] == "RUN_CONFLICT"
    assert duplicate.json()["error"]["details"]["request_id"] == "req-dup"
    assert runner.calls == 1


async def test_cancel_during_active_execution_is_idempotent_and_keeps_partial(config):
    runner = BarrierRunner()
    app = make_app(config, runner)
    async with client_for(app) as client:
        first_task = asyncio.create_task(
            client.post("/internal/v1/runs", json=payload("req-cancel"), headers=AUTH)
        )
        await asyncio.wait_for(runner.started.wait(), timeout=2)

        first_cancel = await client.post("/internal/v1/runs/req-cancel/cancel", headers=AUTH)
        second_cancel = await client.post("/internal/v1/runs/req-cancel/cancel", headers=AUTH)
        stream = await first_task
        final_cancel = await client.post("/internal/v1/runs/req-cancel/cancel", headers=AUTH)
        status = await client.get("/internal/v1/runs/req-cancel", headers=AUTH)

    assert first_cancel.status_code == 202
    assert first_cancel.json()["status"] == "cancelling"
    assert second_cancel.status_code == 202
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
    request = RunRequest.model_validate(payload("req-disconnect"))
    admission = supervisor.admit(request)
    assert admission.queue is not None

    fake_request = DisconnectRequest()
    seen = []
    async for chunk in supervisor.stream(admission.queue, request, fake_request, 0.05):
        seen.append(chunk)
        break

    runner.release.set()
    await asyncio.wait_for(supervisor.wait("req-disconnect"), timeout=2)
    record = app.state.registry.get("req-disconnect")

    assert seen
    assert record is not None
    assert record.status == "completed"
    assert record.content == "partial answer"
