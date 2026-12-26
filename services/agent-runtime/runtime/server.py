"""Internal HTTP interface for the Go backend.

The browser never calls this service. Authentication is a bearer service token
on the private Docker network; Go still owns user authorization and passes only
already-validated scope.

P8.3 adds durable admission/status/cancel control endpoints. Execution tasks
outlive the Go HTTP stream; the registry is the recovery authority.
"""

from __future__ import annotations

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
from fastapi.responses import JSONResponse, Response, StreamingResponse
from pydantic import BaseModel, ConfigDict, Field, field_validator, model_validator

from runtime.config import Config
from runtime.engine import AgentEngine
from runtime.logging import configure, log
from runtime.registry import RunRegistry
from runtime.supervisor import RunSupervisor

TOOL_NAME = r"^[a-z][a-z0-9_]*$"
UUID_TEXT = r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$"
IDENTIFIER = r"\S(?:[^\r\n  ]*\S)?"
MAX_MESSAGE_CHARS = 20000
MAX_CONTEXT_BYTES = 32768
MAX_REQUEST_BYTES = 262144
MAX_TOOL_COUNT = 64


class ApiError(Exception):
    def __init__(
        self,
        status_code: int,
        code: str,
        message: str,
        details: dict[str, Any] | None = None,
    ) -> None:
        super().__init__(message)
        self.status_code = status_code
        self.code = code
        self.message = message
        self.details = details


class ValidatedScope(BaseModel):
    model_config = ConfigDict(extra="forbid")

    type: Literal["system", "all_units", "selected_units", "unit"]
    education_unit_ids: list[str] = Field(default_factory=list)

    @field_validator("education_unit_ids")
    @classmethod
    def _unit_ids(cls, values: list[str]) -> list[str]:
        seen: set[str] = set()
        for value in values:
            if not isinstance(value, str) or not re.fullmatch(UUID_TEXT, value):
                raise ValueError("education_unit_ids must be UUIDs")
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

    @field_validator("request_id")
    @classmethod
    def _request_id_uuid(cls, value: str) -> str:
        if not canonical_uuid(value):
            raise ValueError("request_id must be a canonical UUID")
        return value

    @field_validator("trace_id")
    @classmethod
    def _identifier_shape(cls, value: str) -> str:
        if not re.fullmatch(IDENTIFIER, value):
            raise ValueError("must not have surrounding whitespace or line breaks")
        return value

    @field_validator("conversation_id")
    @classmethod
    def _conversation_is_uuid(cls, value: str) -> str:
        if not re.fullmatch(UUID_TEXT, value):
            raise ValueError("conversation_id must be a UUID")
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


def error_response(
    status_code: int,
    code: str,
    message: str,
    request_id: str | None = None,
    details: dict[str, Any] | None = None,
) -> JSONResponse:
    error: dict[str, Any] = {"code": code, "message": message}
    if request_id:
        error["request_id"] = request_id
    if details is not None:
        error["details"] = details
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


def canonical_uuid(value: str) -> bool:
    """Accept only the canonical lowercase 8-4-4-4-12 UUID representation."""
    try:
        parsed = uuid.UUID(value)
    except (AttributeError, TypeError, ValueError):
        return False
    return str(parsed) == value


def validate_control_request_id(value: str) -> None:
    if not canonical_uuid(value):
        raise ApiError(400, "INVALID_REQUEST", "Invalid request_id.")


def validate_idempotency_key(header: str | None, request_id: str) -> None:
    """When present, the key must equal the request identity.

    Missing is allowed for direct/legacy callers; empty or mismatched is a
    malformed request. The path/body request_id remains the idempotency scope.
    """
    if header is None:
        return
    if not header or header != request_id:
        raise ApiError(400, "INVALID_REQUEST", "Idempotency-Key must match request_id.")


class BodySizeLimitMiddleware:
    """Count the actual ASGI body, not just Content-Length."""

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


def create_app(config: Config | None = None, engine: AgentEngine | None = None) -> FastAPI:
    config = config or Config.from_env()
    configure(config.log_level, config.environment)
    if not config.ready:
        log("config.invalid", level=logging.ERROR, problems=config.problems())
    engine = engine or AgentEngine(config)
    instance_id = config.runtime_instance_id or uuid.uuid4().hex
    registry = RunRegistry(
        config.run_registry_path,
        retention_seconds=config.run_retention_seconds,
        data_dir=config.data_dir,
        require_persistent_storage=config.require_persistent_storage,
    )
    supervisor = RunSupervisor(engine, registry, config, instance_id)

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        interrupted = registry.reconcile(instance_id)
        log("registry.reconciled", interrupted=interrupted, instance_id=instance_id)
        if not engine.ready:
            log(
                "engine.not_ready",
                level=logging.ERROR,
                error_code="ADK_UNAVAILABLE",
                init_error=engine.init_error,
            )
        yield
        await supervisor.shutdown()
        registry.close()
        await engine.close()

    app = FastAPI(
        title="Al-Ulum Agent Runtime",
        version="0.2.0",
        docs_url=None,
        redoc_url=None,
        openapi_url=None,
        lifespan=lifespan,
    )
    app.state.config = config
    app.state.engine = engine
    app.state.registry = registry
    app.state.supervisor = supervisor
    app.add_middleware(BodySizeLimitMiddleware, max_bytes=MAX_REQUEST_BYTES)

    @app.exception_handler(ApiError)
    async def api_error_handler(request: Request, exc: ApiError) -> JSONResponse:
        return error_response(
            exc.status_code,
            exc.code,
            exc.message,
            request_id_from(request),
            exc.details,
        )

    @app.exception_handler(RequestValidationError)
    async def validation_handler(request: Request, exc: RequestValidationError) -> JSONResponse:
        if any("request_id" in error.get("loc", ()) for error in exc.errors()):
            return error_response(
                400, "INVALID_REQUEST", "Invalid request_id.", request_id_from(request)
            )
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
                    "registry": "ok",
                },
            },
        )

    @app.get("/internal/metrics")
    async def metrics(_: None = Depends(require_service_token(config))) -> Response:
        ready_now = config.ready and engine.ready
        values = (
            ("alulum_agent_runtime_ready", ready_now),
            ("alulum_agent_runtime_config_ready", config.ready),
            ("alulum_agent_runtime_engine_ready", engine.ready),
        )
        body = "".join(f"{name} {1 if value else 0}\n" for name, value in values)
        return Response(
            content=body,
            media_type="text/plain; version=0.0.4; charset=utf-8",
        )

    @app.post("/internal/v1/runs")
    async def create_run(
        run_request: RunRequest,
        http_request: Request,
        idempotency_key: str | None = Header(default=None, alias="Idempotency-Key"),
        _: None = Depends(require_service_token(config)),
    ):
        validate_idempotency_key(idempotency_key, run_request.request_id)
        if len(run_request.user_message) > config.max_message_chars:
            raise ApiError(
                422,
                "INVALID_REQUEST",
                f"user_message exceeds {config.max_message_chars} characters.",
            )
        if not engine.ready:
            raise ApiError(503, "ADK_UNAVAILABLE", "Agent runtime is not configured.")

        admission = supervisor.admit(run_request)
        if not admission.created:
            raise ApiError(
                409,
                "RUN_CONFLICT",
                "This request_id has already been admitted.",
                details=admission.record.snapshot(),
            )
        assert admission.queue is not None
        return StreamingResponse(
            supervisor.stream(
                admission.queue,
                run_request,
                http_request,
                config.sse_heartbeat_seconds,
            ),
            media_type="text/event-stream",
            headers={
                "Cache-Control": "no-cache",
                "Connection": "keep-alive",
                "X-Accel-Buffering": "no",
            },
        )

    @app.get("/internal/v1/runs/{request_id}")
    async def get_run(
        request_id: str,
        _: None = Depends(require_service_token(config)),
    ):
        validate_control_request_id(request_id)
        record = registry.get(request_id)
        if record is None:
            raise ApiError(404, "RUN_NOT_FOUND", "The execution could not be resolved.")
        return record.snapshot()

    @app.post("/internal/v1/runs/{request_id}/cancel")
    async def cancel_run(
        request_id: str,
        idempotency_key: str | None = Header(default=None, alias="Idempotency-Key"),
        _: None = Depends(require_service_token(config)),
    ):
        validate_control_request_id(request_id)
        validate_idempotency_key(idempotency_key, request_id)
        record, status_code = supervisor.cancel(request_id)
        return JSONResponse(status_code=status_code, content=record.snapshot())

    return app


app = create_app()
