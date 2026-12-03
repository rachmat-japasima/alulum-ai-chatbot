import asyncio
from types import SimpleNamespace

from google.adk.events import Event
from google.genai import types

from runtime.config import Config
from runtime.engine import AgentEngine

CONVERSATION_ID = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"
UNIT_ID = "9b1d2c3e-4f5a-6b7c-8d9e-0f1a2b3c4d5e"


def make_request(**overrides):
    payload = {
        "request_id": "req-1",
        "trace_id": "trace-1",
        "conversation_id": CONVERSATION_ID,
        "channel": "whatsapp",
        "user_message": "Halo",
        "locale": "id-ID",
        "context": {"user_id": "user-1"},
        "validated_scope": {"type": "unit", "education_unit_ids": [UNIT_ID]},
        "allowed_tools": ["search_knowledge"],
        "response_mode": "stream",
        "timeout_ms": 60000,
    }
    payload.update(overrides)
    return SimpleNamespace(**payload)


def text_event(text, *, partial=True, turn_complete=False):
    return Event(
        author="customer_service_agent",
        content=types.Content(role="model", parts=[types.Part(text=text)]),
        partial=partial,
        turn_complete=turn_complete,
    )


class FakeRunner:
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
        yield text_event("partial")
        raise RuntimeError("provider secret detail")


async def test_engine_maps_events_and_passes_request_state(config):
    runner = FakeRunner(
        [
            text_event("Halo", partial=True),
            text_event("Halo", partial=False, turn_complete=True),
        ]
    )
    engine = AgentEngine(config, runner=runner)

    events = [event async for event in engine.run(make_request())]
    event_types = [event["event_type"] for event in events]

    assert event_types[0] == "run.started"
    assert events[0]["contract_version"] == "1.1"
    assert events[0]["session_id"] == CONVERSATION_ID
    assert event_types[1] == "agent.started"
    assert "message.delta" in event_types
    assert event_types[-2:] == ["message.completed", "run.completed"]
    assert all("request_id" not in event for event in events)

    assert runner.kwargs["session_id"] == CONVERSATION_ID
    assert runner.kwargs["user_id"] == "user-1"
    assert runner.kwargs["new_message"].parts[0].text == "Halo"
    assert runner.kwargs["state_delta"] == {
        "request_id": "req-1",
        "trace_id": "trace-1",
        "conversation_id": CONVERSATION_ID,
        "locale": "id-ID",
        "context": {"user_id": "user-1"},
        "validated_scope": {"type": "unit", "education_unit_ids": [UNIT_ID]},
        "allowed_tools": ["search_knowledge"],
    }


async def test_unconfigured_engine_fails_with_stable_code():
    engine = AgentEngine(Config())

    events = [event async for event in engine.run(make_request())]

    assert events[0]["event_type"] == "run.started"
    assert events[-1]["event_type"] == "run.failed"
    assert events[-1]["status"] == "failed"
    assert events[-1]["error_code"] == "ADK_UNAVAILABLE"
    assert engine.ready is False


async def test_provider_error_is_sanitized(config):
    runner = FakeRunner(
        [Event(author="customer_service_agent", error_code="X", error_message="secret")]
    )
    engine = AgentEngine(config, runner=runner)

    events = [event async for event in engine.run(make_request())]

    assert events[-1]["event_type"] == "run.failed"
    assert events[-1]["error_code"] == "PROVIDER_ERROR"
    assert "message" not in events[-1]


async def test_unexpected_provider_exception_is_sanitized(config):
    engine = AgentEngine(config, runner=ExplodingRunner())

    events = [event async for event in engine.run(make_request())]

    assert events[-1]["event_type"] == "run.failed"
    assert events[-1]["error_code"] == "PROVIDER_ERROR"
    assert "secret" not in str(events)


async def test_request_timeout_budget_is_honored(config):
    runner = FakeRunner([text_event("late")], delay=1)
    engine = AgentEngine(config, runner=runner)

    events = [event async for event in engine.run(make_request(timeout_ms=10))]

    assert events[-1]["event_type"] == "run.failed"
    assert events[-1]["status"] == "timed_out"
    assert events[-1]["error_code"] == "TIMEOUT"
