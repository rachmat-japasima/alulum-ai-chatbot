"""ADK execution engine: model wiring, sessions, timeouts, event translation."""

from __future__ import annotations

import asyncio
import time
import uuid
from collections.abc import AsyncIterator
from typing import Any

import httpx
from google.adk.agents.run_config import RunConfig, StreamingMode
from google.adk.models.lite_llm import LiteLlm
from google.adk.runners import Runner
from google.genai import types

from agents.customer_service import build_customer_service_agent
from runtime.config import Config
from runtime.events import EventTranslator, envelope
from runtime.logging import log
from sessions.service import build_session_service
from tools.knowledge import KnowledgeClient, build_tools

APP_NAME = "alulum-agent-runtime"


class RunTimeoutError(Exception):
    """Raised when a run exceeds AGENT_RUN_TIMEOUT_SECONDS."""


def build_model(config: Config) -> LiteLlm:
    """Provider seam.

    ADK's BaseLlm is the interface; LiteLLM selects the provider from the model
    string (e.g. ``deepseek/deepseek-chat``). Swapping providers is configuration,
    not agent code.
    """
    kwargs: dict[str, Any] = {
        "api_key": config.llm_api_key,
        "timeout": config.llm_timeout_seconds,
        "num_retries": config.llm_max_retries,
    }
    if config.llm_api_base:
        kwargs["api_base"] = config.llm_api_base
    return LiteLlm(model=config.llm_model, **kwargs)


async def next_with_deadline(iterator: AsyncIterator[Any], deadline: float) -> Any:
    """Await the next event without exceeding the run deadline."""
    remaining = deadline - asyncio.get_running_loop().time()
    if remaining <= 0:
        raise RunTimeoutError
    try:
        return await asyncio.wait_for(iterator.__anext__(), timeout=remaining)
    except TimeoutError as exc:
        if asyncio.get_running_loop().time() >= deadline:
            raise RunTimeoutError from exc
        raise  # provider-raised timeout, not the run deadline


class AgentEngine:
    def __init__(
        self,
        config: Config,
        *,
        runner: Runner | None = None,
        http_client: httpx.AsyncClient | None = None,
        session_service: Any | None = None,
    ) -> None:
        self.config = config
        self._runner = runner
        self._http = http_client
        self._owns_http = False
        self._init_error: str | None = None
        self._ready = runner is not None or config.ready

        if runner is not None or not config.ready:
            return

        try:
            self._http = http_client or httpx.AsyncClient()
            self._owns_http = http_client is None
            knowledge = KnowledgeClient(
                base_url=config.go_api_base_url,
                token=config.go_internal_token,
                timeout_seconds=config.tool_timeout_seconds,
                http_client=self._http,
            )
            agent = build_customer_service_agent(
                model=build_model(config),
                tools=build_tools(knowledge),
            )
            self._session_service = session_service or build_session_service(config)
            self._runner = Runner(
                app_name=APP_NAME,
                agent=agent,
                session_service=self._session_service,
                auto_create_session=True,
            )
        except Exception as exc:  # noqa: BLE001 - config/driver failure, reported safely
            self._ready = False
            self._init_error = type(exc).__name__
            log("engine.init_failed", error_code="ENGINE_INIT_FAILED", exception=type(exc).__name__)

    @property
    def ready(self) -> bool:
        return self._ready and self._runner is not None

    @property
    def init_error(self) -> str | None:
        return self._init_error

    async def close(self) -> None:
        if self._owns_http and self._http is not None:
            await self._http.aclose()
            self._http = None

    async def run(self, request: Any) -> AsyncIterator[dict[str, Any]]:
        """Yield normalized contract events for one execution request."""
        run_id = uuid.uuid4().hex
        started = time.monotonic()
        meta = {
            "request_id": request.request_id,
            "trace_id": request.trace_id,
            "conversation_id": request.conversation_id,
        }
        tool_names: list[str] = []
        status = "completed"
        error_code: str | None = None
        events_emitted = 0

        yield envelope(
            "run.started",
            run_id,
            "running",
            session_id=request.conversation_id,
        )
        events_emitted += 1

        if not self.ready or self._runner is None:
            status, error_code = "failed", "ADK_UNAVAILABLE"
            yield envelope(
                "run.failed",
                run_id,
                "failed",
                error_code=error_code,
            )
            log(
                "run.finished",
                run_id=run_id,
                status=status,
                error_code=error_code,
                duration_ms=round((time.monotonic() - started) * 1000),
                **meta,
            )
            return

        yield envelope("agent.started", run_id, "running")
        events_emitted += 1

        translator = EventTranslator(
            run_id,
            provider=self.config.llm_model.split("/", 1)[0],
            model=self.config.llm_model,
        )
        adk_events: AsyncIterator[Any] | None = None
        try:
            budget_seconds = request.timeout_ms / 1000
            deadline = asyncio.get_running_loop().time() + min(
                budget_seconds, self.config.run_timeout_seconds
            )
            adk_events = self._runner.run_async(
                user_id=self._user_id(request),
                session_id=request.conversation_id,
                new_message=types.Content(
                    role="user", parts=[types.Part(text=request.user_message)]
                ),
                state_delta=self._state_delta(request),
                run_config=RunConfig(
                    streaming_mode=(
                        StreamingMode.SSE if self.config.llm_streaming else StreamingMode.NONE
                    )
                ),
            )

            while True:
                try:
                    adk_event = await next_with_deadline(adk_events, deadline)
                except StopAsyncIteration:
                    break
                for event in translator.feed(adk_event):
                    events_emitted += 1
                    if event["event_type"] == "tool.started":
                        tool_names.append(event.get("tool_name", ""))
                    yield event
                    if event["event_type"] == "run.failed":
                        status, error_code = "failed", event["error_code"]
                        return

            yield translator.message_completed()
            yield translator.run_completed()
            events_emitted += 2
        except RunTimeoutError:
            status, error_code = "timed_out", "TIMEOUT"
            events_emitted += 1
            yield translator.run_failed("TIMEOUT", status="timed_out")
        except asyncio.CancelledError:
            status, error_code = "cancelled", "CANCELLED"
            # Best effort: the HTTP client may already be gone. Go also records
            # cancellation from the request context.
            try:
                yield translator.run_cancelled("CANCELLED")
            except (asyncio.CancelledError, GeneratorExit):
                pass
            raise
        except Exception as exc:  # noqa: BLE001 - provider/session failure, sanitized
            status, error_code = "failed", "PROVIDER_ERROR"
            events_emitted += 1
            log("run.exception", exception=type(exc).__name__, error_code=error_code, **meta)
            yield translator.run_failed("PROVIDER_ERROR")
        finally:
            if adk_events is not None:
                await adk_events.aclose()
            log(
                "run.finished",
                run_id=run_id,
                status=status,
                error_code=error_code,
                duration_ms=round((time.monotonic() - started) * 1000),
                tool_names=tool_names,
                events=events_emitted,
                **meta,
            )

    @staticmethod
    def _user_id(request: Any) -> str:
        context = request.context if isinstance(request.context, dict) else {}
        user_id = context.get("user_id")
        return str(user_id)[:128] if user_id else request.conversation_id

    @staticmethod
    def _state_delta(request: Any) -> dict[str, Any]:
        scope = request.validated_scope
        if hasattr(scope, "model_dump"):
            scope = scope.model_dump()
        return {
            "request_id": request.request_id,
            "trace_id": request.trace_id,
            "conversation_id": request.conversation_id,
            "locale": request.locale,
            "context": request.context,
            "validated_scope": scope,
            "allowed_tools": request.allowed_tools,
        }
