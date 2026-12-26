import asyncio
import json
from dataclasses import replace

from fastapi.testclient import TestClient

from runtime.events import envelope
from runtime.server import create_app

CONVERSATION_ID = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"
REQUEST_ID = "11111111-1111-4111-8111-111111111111"
RUN_ID = "run-1"
HEADERS = {
    "Authorization": "Bearer test-internal-token",
    "Idempotency-Key": REQUEST_ID,
}
METRICS_HEADERS = {"Authorization": "Bearer test-internal-token"}


class FakeEngine:
    def __init__(self, events, *, ready=True):
        self.events = events
        self.ready = ready
        self.init_error = None
        self.closed = False

    async def run(self, request, **kwargs):
        for event in self.events:
            yield event

    async def close(self):
        self.closed = True


def body(**overrides):
    payload = {
        "contract_version": "1.1",
        "request_id": REQUEST_ID,
        "trace_id": "trace-1",
        "conversation_id": CONVERSATION_ID,
        "channel": "whatsapp",
        "user_message": "Halo",
        "locale": "id-ID",
        "context": {},
        "validated_scope": {"type": "all_units"},
        "allowed_tools": ["search_knowledge"],
        "response_mode": "stream",
        "timeout_ms": 60000,
    }
    payload.update(overrides)
    return payload


def completed_events():
    return [
        envelope("run.started", RUN_ID, "running", session_id=CONVERSATION_ID),
        envelope("agent.started", RUN_ID, "running"),
        envelope("message.delta", RUN_ID, "streaming", content_delta="Halo"),
        envelope("message.completed", RUN_ID, "completed"),
        envelope(
            "run.completed",
            RUN_ID,
            "completed",
            usage={"provider": "deepseek", "model": "deepseek/deepseek-chat"},
        ),
    ]


def make_client(config, engine):
    return TestClient(create_app(config, engine))


def stream_events(response):
    data_lines = [
        line.removeprefix("data: ")
        for line in response.text.splitlines()
        if line.startswith("data: ")
    ]
    return [json.loads(line) for line in data_lines]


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


def test_readiness_reports_invalid_contracts_configuration(config):
    broken = replace(config, agent_contracts_dir="/nonexistent/contracts-root")
    with make_client(broken, FakeEngine([])) as client:
        response = client.get("/health/ready")

    assert response.status_code == 503
    assert response.json()["checks"]["config"] == "invalid"


def test_metrics_require_service_authentication(config):
    with make_client(config, FakeEngine([])) as client:
        for headers in (None, {"Authorization": "Bearer wrong-token"}):
            response = client.get("/internal/metrics", headers=headers)
            assert response.status_code == 401
            assert response.json()["error"]["code"] == "UNAUTHORIZED"
            assert response.json()["error"]["request_id"]
            assert "alulum_agent_runtime_" not in response.text


def test_metrics_report_ready_runtime(config):
    with make_client(config, FakeEngine([])) as client:
        response = client.get("/internal/metrics", headers=METRICS_HEADERS)

    assert response.status_code == 200
    assert response.headers["content-type"].startswith("text/plain; version=0.0.4")
    assert response.text == (
        "alulum_agent_runtime_ready 1\n"
        "alulum_agent_runtime_config_ready 1\n"
        "alulum_agent_runtime_engine_ready 1\n"
    )
    for secret in ("test-internal-token", "test-llm-key", "test-go-token"):
        assert secret not in response.text


def test_metrics_report_invalid_config_without_secrets(config):
    broken = replace(config, agent_contracts_dir="/nonexistent/contracts-root")
    with make_client(broken, FakeEngine([])) as client:
        response = client.get("/internal/metrics", headers=METRICS_HEADERS)

    assert response.status_code == 200
    assert response.text == (
        "alulum_agent_runtime_ready 0\n"
        "alulum_agent_runtime_config_ready 0\n"
        "alulum_agent_runtime_engine_ready 1\n"
    )
    for secret in ("test-internal-token", "test-llm-key", "test-go-token", "/nonexistent"):
        assert secret not in response.text


def test_metrics_report_unavailable_engine(config):
    with make_client(config, FakeEngine([], ready=False)) as client:
        response = client.get("/internal/metrics", headers=METRICS_HEADERS)

    assert response.status_code == 200
    assert response.text == (
        "alulum_agent_runtime_ready 0\n"
        "alulum_agent_runtime_config_ready 1\n"
        "alulum_agent_runtime_engine_ready 0\n"
    )


def test_run_requires_bearer_token(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post("/internal/v1/runs", json=body())

    assert response.status_code == 401
    assert response.json()["error"]["code"] == "UNAUTHORIZED"
    assert response.json()["error"]["request_id"]


def test_run_rejects_wrong_scheme_and_token(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        wrong_scheme = client.post(
            "/internal/v1/runs",
            json=body(),
            headers={"Authorization": "Basic test-internal-token"},
        )
        wrong_token = client.post(
            "/internal/v1/runs",
            json=body(),
            headers={"Authorization": "Bearer wrong"},
        )

    assert wrong_scheme.status_code == 401
    assert wrong_token.status_code == 401


def test_canonical_request_emits_terminal_stream(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post("/internal/v1/runs", json=body(), headers=HEADERS)

    assert response.status_code == 200
    assert response.headers["content-type"].startswith("text/event-stream")
    events = stream_events(response)
    assert events[0]["event_type"] == "run.started"
    assert events[-1]["event_type"] == "run.completed"
    assert sum(event["event_type"].startswith("run.") for event in events) == 2
    assert all(event["contract_version"] == "1.1" for event in events)
    assert all("request_id" not in event for event in events)


def test_contract_version_must_be_1_1(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(contract_version="1.0"),
            headers=HEADERS,
        )

    assert response.status_code == 422
    assert response.json()["error"]["code"] == "INVALID_REQUEST"
    assert response.json()["error"]["request_id"] == REQUEST_ID


def test_timeout_ms_is_required(config):
    payload = body()
    payload.pop("timeout_ms")
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post("/internal/v1/runs", json=payload, headers=HEADERS)

    assert response.status_code == 422


def test_final_response_mode_is_not_in_the_contract(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(response_mode="final"),
            headers=HEADERS,
        )

    assert response.status_code == 422


def test_blank_message_is_rejected(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(user_message="   "),
            headers=HEADERS,
        )

    assert response.status_code == 422


def test_unknown_request_fields_are_rejected(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(unexpected="value"),
            headers=HEADERS,
        )

    assert response.status_code == 422


def test_invalid_channel_and_conversation_id_are_rejected(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        channel = client.post("/internal/v1/runs", json=body(channel="email"), headers=HEADERS)
        conversation = client.post(
            "/internal/v1/runs", json=body(conversation_id="conv-1"), headers=HEADERS
        )

    assert channel.status_code == 422
    assert conversation.status_code == 422


def test_scope_shape_is_enforced(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        extra = client.post(
            "/internal/v1/runs",
            json=body(validated_scope={"type": "all_units", "scope": "x"}),
            headers=HEADERS,
        )
        bad_unit = client.post(
            "/internal/v1/runs",
            json=body(validated_scope={"type": "unit", "education_unit_ids": ["sd"]}),
            headers=HEADERS,
        )

    assert extra.status_code == 422
    assert bad_unit.status_code == 422


def test_duplicate_tool_names_are_rejected(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(allowed_tools=["search_knowledge", "search_knowledge"]),
            headers=HEADERS,
        )

    assert response.status_code == 422


def test_message_over_configured_limit_is_rejected(config):
    limited = replace(config, max_message_chars=5)
    with make_client(limited, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(user_message="terlalu panjang"),
            headers=HEADERS,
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


def test_chunked_request_without_content_length_is_limited(config):
    def chunks():
        for _ in range(300):
            yield b"x" * 1000

    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            content=chunks(),
            headers=HEADERS,
        )

    assert response.status_code == 413
    assert response.json()["error"]["code"] == "REQUEST_TOO_LARGE"
    assert "content-length" not in response.request.headers
    assert response.request.headers.get("transfer-encoding") == "chunked"


def test_overlong_tool_name_is_rejected(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(allowed_tools=["a" * 65]),
            headers=HEADERS,
        )

    assert response.status_code == 422


def test_stream_emits_keepalive_while_waiting(config):
    class SlowEngine(FakeEngine):
        async def run(self, request, **kwargs):
            await asyncio.sleep(0.05)
            for event in self.events:
                yield event

    fast_heartbeat = replace(config, sse_heartbeat_seconds=0.01)
    with make_client(fast_heartbeat, SlowEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(response_mode="stream"),
            headers=HEADERS,
        )

    assert response.status_code == 200
    assert ": keepalive" in response.text
    assert "event: run.completed" in response.text


def test_idempotency_key_must_match_request_id(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        response = client.post(
            "/internal/v1/runs",
            json=body(),
            headers={
                "Authorization": "Bearer test-internal-token",
                "Idempotency-Key": "other",
            },
        )

    assert response.status_code == 400
    assert response.json()["error"]["code"] == "INVALID_REQUEST"


def test_duplicate_request_id_is_rejected_without_second_execution(config):
    with make_client(config, FakeEngine(completed_events())) as client:
        first = client.post("/internal/v1/runs", json=body(), headers=HEADERS)
        second = client.post("/internal/v1/runs", json=body(), headers=HEADERS)

    assert first.status_code == 200
    assert second.status_code == 409
    assert second.json()["error"]["code"] == "RUN_CONFLICT"


def test_unconfigured_engine_returns_503(config):
    with make_client(config, FakeEngine(completed_events(), ready=False)) as client:
        response = client.post("/internal/v1/runs", json=body(), headers=HEADERS)

    assert response.status_code == 503
    assert response.json()["error"]["code"] == "ADK_UNAVAILABLE"


def test_lifespan_closes_injected_engine(config):
    engine = FakeEngine([])
    with make_client(config, engine):
        pass

    assert engine.closed is True
