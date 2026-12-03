"""Internal HTTP interface for the Go backend.

Aligned with the canonical contract v1.1 in the backend worktree:
``packages/contracts/events/agent-runtime.request.v1.schema.json``.

The browser never calls this service. Authentication is a bearer service token
on the private Docker network; Go still owns user authorization and passes only
already-validated scope.
"""

from __future__ import annotations

import asyncio
import json
import logging
import re
import secrets
import time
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

TOOL_NAME = r"^[a-z][a-z0-9_]*$"
MAX_MESSAGE_CHARS = 20000
MAX_CONTEXT_BYTES = 32768
MAX_REQUEST_BYTES = 262144
MAX_TOOL_COUNT = 64
TERMINAL_EVENTS = {"run.completed", "run.failed", "run.cancelled"}


class ApiError(Exception):
    def __init__(self, status_code: int, code: str, message: str) -> None:
        super().__init__(message)
        self.status_code = status_code
        self.code = code
        self.message = message


class ValidatedScope(BaseModel):
    model_config = ConfigDict(extra="forbid")

    type: Literal["system", "all_units", "selected_units", "unit"]
    education_unit_ids: list[str] = Field(default_factory=list)

    @field_validator("education_unit_ids")
    @classmethod
    def _unit_ids(cls, values: list[str]) -> list[str]:
        seen: set[str] = set()
        for value in values:
            try:
                uuid.UUID(value)
            except (AttributeError, ValueError) as exc:
                raise ValueError("education_unit_ids must be UUIDs") from exc
            if value in seen:
                raise ValueError("education_unit_ids must be unique")
            seen.add(value)
        return values

    @model_validator(mode="after")
    def _scope_cardinality(self) -> ValidatedScope:
        ids = self.education_unit_ids
        if self.type in {"system", "all_units"} and ids:
            raise ValueError("education_unit_ids are only valid for unit scopes")
        if self.type == "unit" and len(ids) != 1:
            raise ValueError("unit scope requires exactly one education_unit_id")
        if self.type == "selected_units" and not ids:
            raise ValueError("selected_units scope requires education_unit_ids")
        return self


class RunRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")

    contract_version: Literal["1.1"]
    request_id: str = Field(min_length=1, max_length=128)
    trace_id: str = Field(min_length=1, max_length=64)
    conversation_id: str
    channel: Literal["web", "whatsapp"]
    user_message: str = Field(min_length=1, max_length=MAX_MESSAGE_CHARS)
    locale: Literal["id-ID"]
    context: dict[str, Any] = Field(default_factory=dict)
    validated_scope: ValidatedScope
    allowed_tools: list[str] = Field(max_length=MAX_TOOL_COUNT)
    response_mode: Literal["stream"]
    timeout_ms: int = Field(ge=1, le=300000)

    @field_validator("request_id", "trace_id")
    @classmethod
    def _identifier_shape(cls, value: str) -> str:
        # Canonical pattern ^\S(?:.*\S)?$; ECMA '.' excludes line terminators.
        if not re.fullmatch(r"\S(?:[^\r\n  ]*\S)?", value):
            raise ValueError("must not have surrounding whitespace or line breaks")
        return value

    @field_validator("conversation_id")
    @classmethod
    def _conversation_is_uuid(cls, value: str) -> str:
        try:
            uuid.UUID(value)
        except (AttributeError, ValueError) as exc:
            raise ValueError("conversation_id must be a UUID") from exc
        return value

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
        seen: set[str] = set()
        for value in values:
            if len(value) > 64 or not re.fullmatch(TOOL_NAME, value):
                raise ValueError("invalid tool name")
            if value in seen:
                raise ValueError("allowed_tools must be unique")
            seen.add(value)
        return values

    @model_validator(mode="after")
    def _bounded_context(self) -> RunRequest:
        try:
            context_size = len(json.dumps(self.context).encode())
        except (TypeError, ValueError) as exc:
            raise ValueError("context must be JSON serializable") from exc
        if context_size > MAX_CONTEXT_BYTES:
            raise ValueError("context too large")
        return self


class RequestIdGuard:
    """In-memory duplicate suppression for the contract's request_id rule.

    ponytail: per-process TTL cache. Use Redis/shared storage before running
    multiple replicas, otherwise a retry can reach another replica.
    """

    def __init__(self, ttl_seconds: float, max_entries: int = 10000) -> None:
        self._ttl = ttl_seconds
        self._max_entries = max_entries
        self._seen: dict[str, float] = {}

    def reserve(self, request_id: str) -> bool:
        now = time.monotonic()
        if len(self._seen) >= self._max_entries:
            self._prune(now)
            if len(self._seen) >= self._max_entries:
                oldest = min(self._seen, key=self._seen.get)
                del self._seen[oldest]

        expiry = self._seen.get(request_id)
        if expiry is not None and expiry > now:
            return False
        self._seen[request_id] = now + self._ttl
        return True

    def _prune(self, now: float) -> None:
        for key, expiry in list(self._seen.items()):
            if expiry <= now:
                del self._seen[key]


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


def request_id_from_headers(headers: Any) -> str:
    """Canonical error envelopes require request_id; use Go's headers or a UUID."""
    normalized = {key.decode("latin-1").lower(): value.decode("latin-1") for key, value in headers}
    for header in ("idempotency-key", "x-request-id"):
        value = normalized.get(header)
        if value:
            return value
    return uuid.uuid4().hex


def request_id_from(request: Request) -> str:
    return request_id_from_headers(request.scope.get("headers", []))


class BodySizeLimitMiddleware:
    """Count the actual ASGI body, not just Content-Length.

    Chunked/streamed requests have no Content-Length; reading up to the limit
    before handing a replayable body to the app closes that bypass.
    """

    def __init__(self, app, max_bytes: int) -> None:
        self.app = app
        self.max_bytes = max_bytes

    async def __call__(self, scope, receive, send) -> None:
        if scope["type"] != "http" or scope.get("method") in {"GET", "HEAD"}:
            await self.app(scope, receive, send)
            return

        chunks: list[bytes] = []
        total = 0
        while True:
            message = await receive()
            if message["type"] == "http.disconnect":
                return
            body = message.get("body", b"")
            total += len(body)
            if total > self.max_bytes:
                response = error_response(
                    413,
                    "REQUEST_TOO_LARGE",
                    "Request body is too large.",
                    request_id_from_headers(scope.get("headers", [])),
                )
                await response(scope, receive, send)
                return
            chunks.append(body)
            if not message.get("more_body", False):
                break

        body = b"".join(chunks)
        body_sent = False

        async def replay():
            nonlocal body_sent
            if not body_sent:
                body_sent = True
                return {"type": "http.request", "body": body, "more_body": False}
            # Preserve disconnect awareness after the buffered body is consumed.
            return await receive()

        await self.app(scope, replay, send)


def require_service_token(config: Config):
    def dependency(authorization: str | None = Header(default=None)):
        token = ""
        if authorization:
            scheme, _, value = authorization.partition(" ")
            if scheme.lower() == "bearer":
                token = value.strip()
        if (
            not config.internal_token
            or not token
            or not secrets.compare_digest(config.internal_token, token)
        ):
            raise ApiError(401, "UNAUTHORIZED", "Invalid service credentials.")

    return dependency


def _sse(event: dict[str, Any]) -> str:
    payload = json.dumps(event, ensure_ascii=False, separators=(",", ":"))
    return f"event: {event['event_type']}\ndata: {payload}\n\n"


STREAM_END = object()


async def _produce(engine: AgentEngine, run_request: RunRequest, queue: asyncio.Queue) -> None:
    try:
        async for event in engine.run(run_request):
            await queue.put(event)
    except asyncio.CancelledError:
        raise
    except Exception as exc:  # noqa: BLE001 - last-resort guard; engine normalizes errors
        await queue.put(exc)
    finally:
        await queue.put(STREAM_END)


async def _stream(
    engine: AgentEngine,
    run_request: RunRequest,
    http_request: Request,
    heartbeat_seconds: float,
) -> AsyncIterator[str]:
    terminal_seen = False
    queue: asyncio.Queue = asyncio.Queue()
    producer = asyncio.create_task(_produce(engine, run_request, queue))
    try:
        while True:
            try:
                item = await asyncio.wait_for(queue.get(), timeout=heartbeat_seconds)
            except TimeoutError:
                if await http_request.is_disconnected():
                    log(
                        "run.client_disconnected",
                        request_id=run_request.request_id,
                        trace_id=run_request.trace_id,
                        conversation_id=run_request.conversation_id,
                    )
                    break
                if not terminal_seen:
                    yield ": keepalive\n\n"
                continue

            if item is STREAM_END:
                break
            if isinstance(item, Exception):
                log(
                    "stream.error",
                    exception=type(item).__name__,
                    request_id=run_request.request_id,
                )
                if not terminal_seen:
                    yield _sse(
                        envelope(
                            "run.failed",
                            uuid.uuid4().hex,
                            "failed",
                            error_code="INTERNAL_ERROR",
                        )
                    )
                break

            if await http_request.is_disconnected():
                log(
                    "run.client_disconnected",
                    run_id=item.get("run_id"),
                    request_id=run_request.request_id,
                    trace_id=run_request.trace_id,
                    conversation_id=run_request.conversation_id,
                )
                break
            yield _sse(item)
            if item["event_type"] in TERMINAL_EVENTS:
                terminal_seen = True
    except asyncio.CancelledError:
        raise
    finally:
        producer.cancel()
        try:
            await producer
        except asyncio.CancelledError:
            pass


def create_app(config: Config | None = None, engine: AgentEngine | None = None) -> FastAPI:
    config = config or Config.from_env()
    configure(config.log_level, config.environment)
    if not config.ready:
        log("config.invalid", level=logging.ERROR, problems=config.problems())
    engine = engine or AgentEngine(config)
    request_guard = RequestIdGuard(config.idempotency_ttl_seconds)

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        if not engine.ready:
            log(
                "engine.not_ready",
                level=logging.ERROR,
                error_code="ADK_UNAVAILABLE",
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
    app.state.request_guard = request_guard
    app.add_middleware(BodySizeLimitMiddleware, max_bytes=MAX_REQUEST_BYTES)

    @app.exception_handler(ApiError)
    async def api_error_handler(request: Request, exc: ApiError) -> JSONResponse:
        return error_response(exc.status_code, exc.code, exc.message, request_id_from(request))

    @app.exception_handler(RequestValidationError)
    async def validation_handler(request: Request, exc: RequestValidationError) -> JSONResponse:
        return error_response(
            422, "INVALID_REQUEST", "Request validation failed.", request_id_from(request)
        )

    @app.exception_handler(Exception)
    async def unhandled_handler(request: Request, exc: Exception) -> JSONResponse:
        log("http.error", level=logging.ERROR, exception=type(exc).__name__)
        return error_response(500, "INTERNAL_ERROR", "Internal error.", request_id_from(request))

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
        idempotency_key: str | None = Header(default=None, alias="Idempotency-Key"),
        _: None = Depends(require_service_token(config)),
    ):
        if idempotency_key is not None and idempotency_key != run_request.request_id:
            raise ApiError(
                400,
                "INVALID_REQUEST",
                "Idempotency-Key must match request_id.",
            )
        if len(run_request.user_message) > config.max_message_chars:
            raise ApiError(
                422,
                "INVALID_REQUEST",
                f"user_message exceeds {config.max_message_chars} characters.",
            )
        if not engine.ready:
            raise ApiError(503, "ADK_UNAVAILABLE", "Agent runtime is not configured.")
        if not request_guard.reserve(run_request.request_id):
            raise ApiError(
                409,
                "RUN_CONFLICT",
                "This request_id has already been processed.",
            )

        return StreamingResponse(
            _stream(engine, run_request, http_request, config.sse_heartbeat_seconds),
            media_type="text/event-stream",
            headers={
                "Cache-Control": "no-cache",
                "Connection": "keep-alive",
                "X-Accel-Buffering": "no",
            },
        )

    return app


app = create_app()
