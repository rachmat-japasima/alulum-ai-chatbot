"""Internal HTTP interface for the Go backend.

The browser never calls this service. Authentication is a shared service
token on the private Docker network; Go still owns user authorization and
passes only already-validated scope.
"""

from __future__ import annotations

import asyncio
import json
import logging
import re
import secrets
import uuid
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from typing import Any, Literal

from fastapi import Depends, FastAPI, Header, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse, StreamingResponse
from pydantic import BaseModel, ConfigDict, Field, field_validator, model_validator

from runtime.config import Config
from runtime.engine import AgentEngine
from runtime.events import envelope
from runtime.logging import configure, log

SAFE_ID = r"^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$"
TOOL_NAME = r"^[a-z][a-z0-9_]{0,63}$"
MAX_MESSAGE_CHARS = 32000
MAX_SCOPE_BYTES = 8192
MAX_CONTEXT_BYTES = 32768
MAX_REQUEST_BYTES = 262144


class ApiError(Exception):
    def __init__(self, status_code: int, code: str, message: str) -> None:
        super().__init__(message)
        self.status_code = status_code
        self.code = code
        self.message = message


class RunRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")

    request_id: str = Field(pattern=SAFE_ID)
    trace_id: str | None = Field(default=None, pattern=SAFE_ID)
    conversation_id: str = Field(pattern=SAFE_ID)
    channel: str = Field(default="api", max_length=32)
    user_message: str = Field(min_length=1, max_length=MAX_MESSAGE_CHARS)
    locale: str = Field(default="id-ID", max_length=16)
    validated_context: dict[str, Any] = Field(default_factory=dict)
    validated_scope: dict[str, Any] = Field(default_factory=dict)
    allowed_tools: list[str] = Field(default_factory=list, max_length=32)
    response_mode: Literal["stream", "final"] = "stream"

    @field_validator("user_message")
    @classmethod
    def _message_not_blank(cls, value: str) -> str:
        cleaned = value.strip()
        if not cleaned:
            raise ValueError("must not be blank")
        return cleaned

    @field_validator("allowed_tools")
    @classmethod
    def _tool_names(cls, values: list[str]) -> list[str]:
        for value in values:
            if not re.fullmatch(TOOL_NAME, value):
                raise ValueError("invalid tool name")
        return values

    @model_validator(mode="after")
    def _bounded_context(self) -> RunRequest:
        try:
            scope_size = len(json.dumps(self.validated_scope).encode())
            context_size = len(json.dumps(self.validated_context).encode())
        except (TypeError, ValueError) as exc:
            raise ValueError("context must be JSON serializable") from exc
        if scope_size > MAX_SCOPE_BYTES:
            raise ValueError("validated_scope too large")
        if context_size > MAX_CONTEXT_BYTES:
            raise ValueError("validated_context too large")
        return self


def error_response(
    status_code: int,
    code: str,
    message: str,
    request_id: str | None = None,
) -> JSONResponse:
    error: dict[str, Any] = {"code": code, "message": message}
    if request_id:
        error["request_id"] = request_id
    return JSONResponse(status_code=status_code, content={"error": error})


def require_service_token(config: Config):
    def dependency(x_internal_token: str | None = Header(default=None, alias="X-Internal-Token")):
        if (
            not config.internal_token
            or not x_internal_token
            or not secrets.compare_digest(config.internal_token, x_internal_token)
        ):
            raise ApiError(401, "UNAUTHORIZED", "Invalid service credentials.")

    return dependency


def _sse(event: dict[str, Any]) -> str:
    payload = json.dumps(event, ensure_ascii=False, separators=(",", ":"))
    return f"event: {event['event_type']}\ndata: {payload}\n\n"


async def _stream(
    engine: AgentEngine, run_request: RunRequest, http_request: Request
) -> AsyncIterator[str]:
    try:
        async for event in engine.run(run_request):
            if await http_request.is_disconnected():
                log(
                    "run.client_disconnected",
                    run_id=event.get("run_id"),
                    request_id=run_request.request_id,
                    trace_id=run_request.trace_id,
                    conversation_id=run_request.conversation_id,
                )
                break
            yield _sse(event)
    except asyncio.CancelledError:
        raise
    except Exception as exc:  # noqa: BLE001 - last-resort guard; engine normalizes errors
        log("stream.error", exception=type(exc).__name__, request_id=run_request.request_id)
        yield _sse(
            envelope(
                "run.failed",
                uuid.uuid4().hex,
                "failed",
                request_id=run_request.request_id,
                trace_id=run_request.trace_id,
                conversation_id=run_request.conversation_id,
                error_code="INTERNAL_ERROR",
                message="Agent execution failed.",
            )
        )


async def _final(engine: AgentEngine, run_request: RunRequest) -> dict[str, Any]:
    events = [event async for event in engine.run(run_request)]
    failed = next((event for event in events if event["event_type"] == "run.failed"), None)
    if failed is not None:
        status_code = {
            "UNCONFIGURED": 503,
            "RUN_TIMEOUT": 504,
            "LLM_ERROR": 502,
        }.get(failed.get("error_code", ""), 500)
        raise ApiError(
            status_code,
            failed.get("error_code", "INTERNAL_ERROR"),
            failed.get("message", "Agent execution failed."),
        )

    completed = next(
        (event for event in reversed(events) if event["event_type"] == "run.completed"), {}
    )
    message = next(
        (
            event.get("content", "")
            for event in reversed(events)
            if event["event_type"] == "message.completed"
        ),
        "",
    )
    first = events[0] if events else {}
    return {
        "run_id": first.get("run_id"),
        "status": "completed",
        "agent_id": first.get("agent_id"),
        "message": message,
        "usage": completed.get("usage"),
        "events": events,
    }


def create_app(config: Config | None = None, engine: AgentEngine | None = None) -> FastAPI:
    config = config or Config.from_env()
    configure(config.log_level, config.environment)
    if not config.ready:
        log("config.invalid", level=logging.ERROR, problems=config.problems())
    engine = engine or AgentEngine(config)

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        if not engine.ready:
            log(
                "engine.not_ready",
                level=logging.ERROR,
                error_code="UNCONFIGURED",
                init_error=engine.init_error,
            )
        yield
        await engine.close()

    app = FastAPI(
        title="Al-Ulum Agent Runtime",
        version="0.1.0",
        docs_url=None,
        redoc_url=None,
        openapi_url=None,
        lifespan=lifespan,
    )
    app.state.config = config
    app.state.engine = engine

    @app.exception_handler(ApiError)
    async def api_error_handler(_: Request, exc: ApiError) -> JSONResponse:
        return error_response(exc.status_code, exc.code, exc.message)

    @app.exception_handler(RequestValidationError)
    async def validation_handler(_: Request, exc: RequestValidationError) -> JSONResponse:
        return error_response(422, "INVALID_REQUEST", "Request validation failed.")

    @app.exception_handler(Exception)
    async def unhandled_handler(_: Request, exc: Exception) -> JSONResponse:
        log("http.error", level=logging.ERROR, exception=type(exc).__name__)
        return error_response(500, "INTERNAL_ERROR", "Internal error.")

    @app.middleware("http")
    async def request_size_limit(request: Request, call_next):
        length = request.headers.get("content-length")
        if length:
            try:
                too_large = int(length) > MAX_REQUEST_BYTES
            except ValueError:
                too_large = True
            if too_large:
                return error_response(413, "REQUEST_TOO_LARGE", "Request body is too large.")
        return await call_next(request)

    @app.get("/health/live")
    async def live() -> dict[str, str]:
        return {"status": "ok", "service": "agent-runtime"}

    @app.get("/health/ready")
    async def ready() -> JSONResponse:
        ready_now = config.ready and engine.ready
        return JSONResponse(
            status_code=200 if ready_now else 503,
            content={
                "status": "ready" if ready_now else "not_ready",
                "checks": {
                    "config": "ok" if config.ready else "invalid",
                    "engine": "ok" if engine.ready else "unavailable",
                },
            },
        )

    @app.post("/internal/v1/runs")
    async def create_run(
        run_request: RunRequest,
        http_request: Request,
        _: None = Depends(require_service_token(config)),
    ):
        if len(run_request.user_message) > config.max_message_chars:
            raise ApiError(
                422,
                "INVALID_REQUEST",
                f"user_message exceeds {config.max_message_chars} characters.",
            )

        if run_request.response_mode == "final":
            return await _final(engine, run_request)

        return StreamingResponse(
            _stream(engine, run_request, http_request),
            media_type="text/event-stream",
            headers={
                "Cache-Control": "no-cache",
                "Connection": "keep-alive",
                "X-Accel-Buffering": "no",
            },
        )

    return app


app = create_app()
