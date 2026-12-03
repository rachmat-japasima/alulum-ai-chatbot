"""Normalized execution events returned to the Go backend.

The event names follow docs/09-api-contracts.md. The exact payload is
provisional until the Go contract is adopted; see docs/internal-contract.md.
Hidden model reasoning (`part.thought`) is never forwarded.
"""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Any

SCHEMA_VERSION = "1"
AGENT_ID = "customer_service_agent"

FUNCTION_RESPONSE_ERROR = "error"


def utc_now() -> str:
    return datetime.now(UTC).isoformat()


def envelope(
    event_type: str,
    run_id: str,
    status: str,
    *,
    request_id: str | None = None,
    trace_id: str | None = None,
    conversation_id: str | None = None,
    **fields: Any,
) -> dict[str, Any]:
    event: dict[str, Any] = {
        "schema_version": SCHEMA_VERSION,
        "event_type": event_type,
        "run_id": run_id,
        "agent_id": AGENT_ID,
        "status": status,
        "timestamp": utc_now(),
    }
    for key, value in (
        ("request_id", request_id),
        ("trace_id", trace_id),
        ("conversation_id", conversation_id),
    ):
        if value is not None:
            event[key] = value
    event.update(fields)
    return event


class EventTranslator:
    """Converts ADK events into the runtime's normalized event contract."""

    def __init__(
        self,
        run_id: str,
        *,
        request_id: str | None = None,
        trace_id: str | None = None,
        conversation_id: str | None = None,
    ) -> None:
        self.run_id = run_id
        self.request_id = request_id
        self.trace_id = trace_id
        self.conversation_id = conversation_id
        self._text: list[str] = []
        self._streamed_this_turn = False
        self.usage: dict[str, int] | None = None
        self.failed = False

    def _event(self, event_type: str, status: str, **fields: Any) -> dict[str, Any]:
        return envelope(
            event_type,
            self.run_id,
            status,
            request_id=self.request_id,
            trace_id=self.trace_id,
            conversation_id=self.conversation_id,
            **fields,
        )

    @property
    def text(self) -> str:
        return "".join(self._text)

    def feed(self, adk_event: Any) -> list[dict[str, Any]]:
        """Translate one ADK event; returns zero or more contract events."""
        if getattr(adk_event, "error_code", None):
            self.failed = True
            return [
                self._event(
                    "run.failed",
                    "failed",
                    error_code="LLM_ERROR",
                    message="The model provider returned an error.",
                )
            ]

        events: list[dict[str, Any]] = []
        content = getattr(adk_event, "content", None)
        for part in getattr(content, "parts", None) or []:
            if getattr(part, "thought", False):
                continue

            function_call = getattr(part, "function_call", None)
            if function_call is not None and getattr(function_call, "name", None):
                events.append(
                    self._event(
                        "tool.started",
                        "running",
                        tool_name=function_call.name,
                        tool_call_id=getattr(function_call, "id", None),
                    )
                )
                continue

            function_response = getattr(part, "function_response", None)
            if function_response is not None and getattr(function_response, "name", None):
                response = getattr(function_response, "response", None)
                ok = not (
                    isinstance(response, dict) and response.get("status") == FUNCTION_RESPONSE_ERROR
                )
                events.append(
                    self._event(
                        "tool.completed",
                        "ok" if ok else "error",
                        tool_name=function_response.name,
                        tool_call_id=getattr(function_response, "id", None),
                    )
                )
                continue

            text = getattr(part, "text", None)
            if text:
                partial = bool(getattr(adk_event, "partial", False))
                if partial or not self._streamed_this_turn:
                    self._text.append(text)
                    self._streamed_this_turn = True
                    events.append(self._event("message.delta", "streaming", content_delta=text))

        usage = getattr(adk_event, "usage_metadata", None)
        if usage is not None:
            self.usage = {
                key: value
                for key, value in (
                    ("prompt_tokens", getattr(usage, "prompt_token_count", None)),
                    ("completion_tokens", getattr(usage, "candidates_token_count", None)),
                    ("total_tokens", getattr(usage, "total_token_count", None)),
                )
                if value is not None
            }

        if getattr(adk_event, "turn_complete", False):
            self._streamed_this_turn = False
        return events

    def message_completed(self) -> dict[str, Any]:
        return self._event("message.completed", "completed", content=self.text)

    def run_completed(self) -> dict[str, Any]:
        fields = {"usage": self.usage} if self.usage else {}
        return self._event("run.completed", "completed", **fields)

    def run_failed(self, error_code: str, message: str) -> dict[str, Any]:
        return self._event("run.failed", "failed", error_code=error_code, message=message)
