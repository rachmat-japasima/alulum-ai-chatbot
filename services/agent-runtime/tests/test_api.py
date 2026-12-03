import json
from dataclasses import replace

from fastapi.testclient import TestClient

from runtime.events import envelope
from runtime.server import create_app

HEADERS = {"X-Internal-Token": "test-internal-token"}
RUN_ID = "run-1"


class FakeEngine:
    def __init__(self, events, *, ready=True):
        self.events = events
        self.ready = ready
        self.init_error = None
        self.closed = False

    async def run(self, request):
        for event in self.events:
            yield event

    async def close(self):
        self.closed = True


def body(**overrides):
    payload = {
        "request_id": "req-1",
        "conversation_id": "conv-1",
        "user_message": "Halo",
        "allowed_tools": ["search_knowledge"],
        "response_mode": "final",
    }
    payload.update(overrides)
    return payload


def completed_events():
    return [
        envelope("run.started", RUN_ID, "running", request_id="req-1"),
        envelope("agent.started", RUN_ID, "running", request_id="req-1"),
        envelope("message.delta", RUN_ID, "streaming", content_delta="Halo"),
        envelope("message.completed", RUN_ID, "completed", content="Halo"),
        envelope("run.completed", RUN_ID, "completed", usage={"total_tokens": 3}),
    ]


def make_client(config, engine):
    return TestClient(create_app(config, engine))


def test_liveness_does_not_require_configuration(config):
    with make_client(config, FakeEngine([])) as client:
        response = client.get("/health/live")

    assert response.status_code == 200
    assert response.json() == {"status": "ok", "service": "agent-runtime"}


def test_readiness_reports_unavailable_engine(config):
    with make_client(config, FakeEngine([], ready=False)) as client:
        response = client.get("/health/ready")

    assert response.status_code == 503
    assert response.json()["checks"]["engine"] == "unavailable"


def test_readiness_ok_when_config_and_engine_are_ready(config):
    with make_client(config, FakeEngine([])) as client:
        response = client.get("/health/ready")

    assert response.status_code == 200
    assert response.json()["status"] == "ready"


def test_run_requires_service_token(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post("/internal/v1/runs", json=body())

    assert response.status_code == 401
    assert response.json()["error"]["code"] == "UNAUTHORIZED"


def test_run_rejects_wrong_service_token(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(),
            headers={"X-Internal-Token": "wrong"},
        )

    assert response.status_code == 401


def test_blank_message_is_rejected(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post("/internal/v1/runs", json=body(user_message="   "), headers=HEADERS)

    assert response.status_code == 422
    assert response.json()["error"]["code"] == "INVALID_REQUEST"


def test_unknown_request_fields_are_rejected(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post("/internal/v1/runs", json=body(unexpected="value"), headers=HEADERS)

    assert response.status_code == 422


def test_message_over_configured_limit_is_rejected(config):
    limited = replace(config, max_message_chars=5)
    with make_client(limited, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs", json=body(user_message="terlalu panjang"), headers=HEADERS
        )

    assert response.status_code == 422
    assert "exceeds 5" in response.json()["error"]["message"]


def test_oversized_request_body_is_rejected_before_parsing(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(user_message="x" * 270000),
            headers=HEADERS,
        )

    assert response.status_code == 413
    assert response.json()["error"]["code"] == "REQUEST_TOO_LARGE"


def test_final_mode_returns_message_and_events(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post("/internal/v1/runs", json=body(), headers=HEADERS)

    payload = response.json()
    assert response.status_code == 200
    assert payload["run_id"] == RUN_ID
    assert payload["message"] == "Halo"
    assert payload["usage"] == {"total_tokens": 3}
    assert payload["events"][-1]["event_type"] == "run.completed"


def test_final_mode_maps_provider_failure_to_502(config):
    events = [
        envelope(
            "run.failed",
            RUN_ID,
            "failed",
            error_code="LLM_ERROR",
            message="Agent execution failed.",
        )
    ]
    with make_client(config, FakeEngine(events)) as client:
        response = client.post("/internal/v1/runs", json=body(), headers=HEADERS)

    assert response.status_code == 502
    assert response.json()["error"]["code"] == "LLM_ERROR"


def test_unconfigured_engine_returns_503(config):
    events = [
        envelope(
            "run.failed",
            RUN_ID,
            "failed",
            error_code="UNCONFIGURED",
            message="Agent runtime is not configured.",
        )
    ]
    with make_client(config, FakeEngine(events, ready=False)) as client:
        response = client.post("/internal/v1/runs", json=body(), headers=HEADERS)

    assert response.status_code == 503
    assert response.json()["error"]["code"] == "UNCONFIGURED"


def test_stream_mode_emits_sse_events(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(response_mode="stream"),
            headers=HEADERS,
        )

    assert response.status_code == 200
    assert response.headers["content-type"].startswith("text/event-stream")
    assert "event: message.delta" in response.text

    data_lines = [
        line.removeprefix("data: ")
        for line in response.text.splitlines()
        if line.startswith("data: ")
    ]
    event_types = [json.loads(line)["event_type"] for line in data_lines]
    assert event_types[0] == "run.started"
    assert event_types[-1] == "run.completed"


def test_lifespan_closes_injected_engine(config):
    engine = FakeEngine([])
    with make_client(config, engine):
        pass

    assert engine.closed is True
