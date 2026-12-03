"""Normalized execution events returned to the Go backend.

Aligned with the canonical contract v1.1 in the backend worktree:
``packages/contracts/events/agent-runtime.event.v1.schema.json``.

Only canonical fields are emitted. Hidden model reasoning (``part.thought``)
and raw tool payloads are never forwarded.
"""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Any

CONTRACT_VERSION = "1.1"
AGENT_ID = "customer_service_agent"

FUNCTION_RESPONSE_ERROR = "error"

STATUS_RUNNING = "running"
STATUS_STREAMING = "streaming"
STATUS_COMPLETED = "completed"
STATUS_FAILED = "failed"
STATUS_CANCELLED = "cancelled"
STATUS_TIMED_OUT = "timed_out"


def utc_now() -> str:
    return datetime.now(UTC).isoformat()


def envelope(event_type: str, run_id: str, status: str, **fields: Any) -> dict[str, Any]:
    event: dict[str, Any] = {
        "contract_version": CONTRACT_VERSION,
        "run_id": run_id,
        "event_type": event_type,
        "agent_id": AGENT_ID,
        "status": status,
        "timestamp": utc_now(),
    }
    event.update(fields)
    return event


class EventTranslator:
    """Converts ADK events into canonical ADK→Go events."""

    def __init__(
        self,
        run_id: str,
        *,
        provider: str | None = None,
        model: str | None = None,
    ) -> None:
        self.run_id = run_id
        self.provider = provider
        self.model = model
        self._streamed_this_turn = False
        self.usage: dict[str, Any] | None = None
        self.evidence: dict[str, dict[str, str]] = {}
        self.failed = False

    def _event(self, event_type: str, status: str, **fields: Any) -> dict[str, Any]:
        return envelope(event_type, self.run_id, status, **fields)

    def _collect_evidence(self, response: Any) -> None:
        """Keep only evidence identifiers; never forward chunk content."""
        results = response.get("results") if isinstance(response, dict) else None
        if not isinstance(results, list):
            return
        for item in results:
            if not isinstance(item, dict):
                continue
            source_id = item.get("chunk_id") or item.get("source_id") or item.get("document_id")
            if not isinstance(source_id, str) or not source_id:
                continue
            evidence: dict[str, str] = {"source_id": source_id[:256]}
            title = item.get("title") or item.get("document_title")
            if isinstance(title, str) and title:
                evidence["document_title"] = title[:256]
            document_id = item.get("document_id")
            if isinstance(document_id, str) and document_id and document_id != source_id:
                evidence["reference"] = document_id[:256]
            self.evidence.setdefault(source_id, evidence)

    def feed(self, adk_event: Any) -> list[dict[str, Any]]:
        """Translate one ADK event; returns zero or more contract events."""
        if getattr(adk_event, "error_code", None):
            self.failed = True
            return [self.run_failed("PROVIDER_ERROR")]

        events: list[dict[str, Any]] = []
        content = getattr(adk_event, "content", None)
        for part in getattr(content, "parts", None) or []:
            if getattr(part, "thought", False):
                continue

            function_call = getattr(part, "function_call", None)
            if function_call is not None and getattr(function_call, "name", None):
                events.append(
                    self._event("tool.started", STATUS_RUNNING, tool_name=function_call.name)
                )
                continue

            function_response = getattr(part, "function_response", None)
            if function_response is not None and getattr(function_response, "name", None):
                response = getattr(function_response, "response", None)
                self._collect_evidence(response)
                ok = not (
                    isinstance(response, dict) and response.get("status") == FUNCTION_RESPONSE_ERROR
                )
                events.append(
                    self._event(
                        "tool.completed",
                        STATUS_COMPLETED if ok else STATUS_FAILED,
                        tool_name=function_response.name,
                    )
                )
                continue

            text = getattr(part, "text", None)
            if text:
                partial = bool(getattr(adk_event, "partial", False))
                if partial or not self._streamed_this_turn:
                    self._streamed_this_turn = True
                    events.append(
                        self._event("message.delta", STATUS_STREAMING, content_delta=text)
                    )

        usage = getattr(adk_event, "usage_metadata", None)
        if usage is not None:
            normalized: dict[str, Any] = {}
            if self.provider:
                normalized["provider"] = self.provider
            if self.model:
                normalized["model"] = self.model
            input_tokens = getattr(usage, "prompt_token_count", None)
            if input_tokens is not None:
                normalized["input_tokens"] = input_tokens
            output_tokens = getattr(usage, "candidates_token_count", None)
            if output_tokens is not None:
                normalized["output_tokens"] = output_tokens
            self.usage = normalized or None

        if getattr(adk_event, "turn_complete", False):
            self._streamed_this_turn = False
        return events

    def message_completed(self) -> dict[str, Any]:
        fields = {"evidence": list(self.evidence.values())} if self.evidence else {}
        return self._event("message.completed", STATUS_COMPLETED, **fields)

    def run_completed(self) -> dict[str, Any]:
        fields = {"usage": self.usage} if self.usage else {}
        return self._event("run.completed", STATUS_COMPLETED, **fields)

    def run_failed(self, error_code: str, *, status: str = STATUS_FAILED) -> dict[str, Any]:
        return self._event("run.failed", status, error_code=error_code)

    def run_cancelled(self, error_code: str = "CANCELLED") -> dict[str, Any]:
        return self._event("run.cancelled", STATUS_CANCELLED, error_code=error_code)
