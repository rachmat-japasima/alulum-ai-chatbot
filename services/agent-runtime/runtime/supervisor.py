"""Owns ADK execution tasks independently of the Go HTTP stream.

A Go disconnect stops the SSE reader, not the provider execution. The durable
registry is the authority for admission, status, cancellation, and terminal
results across restarts.
"""

from __future__ import annotations

import asyncio
import json
import uuid
from collections.abc import AsyncIterator
from dataclasses import dataclass
from typing import Any

from runtime.config import Config
from runtime.events import envelope
from runtime.logging import log
from runtime.registry import RunRecord, RunRegistry

STREAM_END = object()
TERMINAL_EVENTS = {"run.completed", "run.failed", "run.cancelled"}


@dataclass
class Admission:
    record: RunRecord
    created: bool
    queue: asyncio.Queue | None


class RunSupervisor:
    def __init__(
        self,
        engine: Any,
        registry: RunRegistry,
        config: Config,
        instance_id: str,
    ) -> None:
        self._engine = engine
        self._registry = registry
        self._config = config
        self._instance_id = instance_id
        self._tasks: dict[str, asyncio.Task] = {}
        self._queues: dict[str, asyncio.Queue] = {}
        self._aborts: dict[str, asyncio.Event] = {}
        self._done: dict[str, asyncio.Event] = {}
        self._cancels: dict[str, asyncio.Task] = {}
        self._detached: set[str] = set()
        self._shutting_down = False

    def admit(self, request: Any) -> Admission:
        run_id = uuid.uuid4().hex
        record, created = self._registry.admit(
            request_id=request.request_id,
            run_id=run_id,
            session_id=request.conversation_id,
            instance_id=self._instance_id,
        )
        if not created:
            return Admission(record=record, created=False, queue=None)

        queue: asyncio.Queue = asyncio.Queue()
        abort = asyncio.Event()
        done = asyncio.Event()
        self._queues[request.request_id] = queue
        self._aborts[request.request_id] = abort
        self._done[request.request_id] = done
        task = asyncio.create_task(self._execute(request, run_id, queue, abort))
        self._tasks[request.request_id] = task
        task.add_done_callback(lambda _: self._cleanup(request.request_id))
        return Admission(record=record, created=True, queue=queue)

    def cancel(self, request_id: str) -> tuple[RunRecord, int]:
        record, outcome = self._registry.cancel(request_id)
        if outcome != "active":
            return record, 200

        abort = self._aborts.get(request_id)
        if abort is not None:
            abort.set()
        task = self._tasks.get(request_id)
        if task is not None and not task.done():
            existing = self._cancels.get(request_id)
            if existing is None or existing.done():
                self._cancels[request_id] = asyncio.create_task(
                    self._force_cancel(task, request_id)
                )
        return record, 202

    async def wait(self, request_id: str) -> None:
        done = self._done.get(request_id)
        if done is not None:
            await done.wait()
        elif request_id not in self._tasks:
            return

    async def stream(
        self,
        queue: asyncio.Queue,
        request: Any,
        http_request: Any,
        heartbeat_seconds: float,
    ) -> AsyncIterator[str]:
        terminal_seen = False
        try:
            while True:
                try:
                    item = await asyncio.wait_for(queue.get(), timeout=heartbeat_seconds)
                except TimeoutError:
                    if await http_request.is_disconnected():
                        self._detach(request.request_id)
                        self._log_disconnect(request)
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
                        request_id=request.request_id,
                    )
                    if not terminal_seen:
                        yield self._sse(
                            envelope(
                                "run.failed",
                                uuid.uuid4().hex,
                                "failed",
                                error_code="INTERNAL_ERROR",
                            )
                        )
                    break

                if await http_request.is_disconnected():
                    self._detach(request.request_id)
                    self._log_disconnect(request)
                    break
                yield self._sse(item)
                if item["event_type"] in TERMINAL_EVENTS:
                    terminal_seen = True
        except asyncio.CancelledError:
            raise
        finally:
            # Do not cancel the execution task: Go may have lost the connection.
            pass

    async def shutdown(self) -> None:
        self._shutting_down = True
        force_cancels = [task for task in self._cancels.values() if not task.done()]
        for task in force_cancels:
            task.cancel()
        tasks = [task for task in self._tasks.values() if not task.done()]
        for task in tasks:
            task.cancel()
        if tasks or force_cancels:
            await asyncio.gather(*tasks, *force_cancels, return_exceptions=True)
        self._registry.interrupt_instance(self._instance_id)

    async def _execute(
        self,
        request: Any,
        run_id: str,
        queue: asyncio.Queue,
        abort: asyncio.Event,
    ) -> None:
        content_parts: list[str] = []
        evidence: list[dict[str, Any]] = []
        usage: dict[str, Any] | None = None

        try:
            record = self._registry.claim(request.request_id)
            if record is None:
                self._put(request.request_id, queue, STREAM_END)
                return
            if record.status != "running":
                self._put(
                    request.request_id,
                    queue,
                    envelope(
                        "run.started",
                        record.run_id,
                        "running",
                        session_id=record.session_id,
                    ),
                )
                if record.status == "cancelling":
                    self._registry.finish(
                        request.request_id, status="cancelled", error_code="CANCELLED"
                    )
                    self._put(
                        request.request_id,
                        queue,
                        envelope(
                            "run.cancelled",
                            record.run_id,
                            "cancelled",
                            error_code="CANCELLED",
                        ),
                    )
                self._put(request.request_id, queue, STREAM_END)
                return

            terminal = False
            async for event in self._engine.run(request, run_id=run_id, abort_signal=abort):
                self._registry.record_event(request.request_id, event)
                event_type = event["event_type"]
                if event_type == "message.delta":
                    delta = event.get("content_delta")
                    if isinstance(delta, str):
                        content_parts.append(delta)
                elif event_type == "message.completed":
                    if isinstance(event.get("evidence"), list):
                        evidence = event["evidence"]
                elif event_type == "run.completed":
                    if isinstance(event.get("usage"), dict):
                        usage = event["usage"]

                if event_type in TERMINAL_EVENTS:
                    terminal = True
                    final = self._registry.finish(
                        request.request_id,
                        status=_terminal_status(event),
                        error_code=event.get("error_code"),
                        content="".join(content_parts),
                        evidence=evidence,
                        usage=usage,
                    )
                    self._put(
                        request.request_id,
                        queue,
                        _final_event(event, final, run_id),
                    )
                    break
                self._put(request.request_id, queue, event)

            if terminal:
                return
            record = self._registry.get(request.request_id)
            cancelled = abort.is_set() or (record is not None and record.cancel_requested)
            if cancelled:
                final = self._registry.finish(
                    request.request_id,
                    status="cancelled",
                    error_code="CANCELLED",
                    content="".join(content_parts),
                    evidence=evidence,
                    usage=usage,
                )
                self._put(
                    request.request_id,
                    queue,
                    envelope(
                        "run.cancelled",
                        run_id,
                        "cancelled",
                        error_code=(final.error_code if final else "CANCELLED") or "CANCELLED",
                    ),
                )
            else:
                self._registry.finish(
                    request.request_id,
                    status="failed",
                    error_code="INTERNAL_ERROR",
                    content="".join(content_parts),
                    evidence=evidence,
                    usage=usage,
                )
                self._put(
                    request.request_id,
                    queue,
                    envelope("run.failed", run_id, "failed", error_code="INTERNAL_ERROR"),
                )
        except asyncio.CancelledError:
            if self._shutting_down:
                self._registry.finish(
                    request.request_id,
                    status="interrupted",
                    error_code="RUNTIME_INTERRUPTED",
                    content="".join(content_parts),
                    evidence=evidence,
                    usage=usage,
                    force=True,
                )
                self._put(
                    request.request_id,
                    queue,
                    envelope(
                        "run.failed",
                        run_id,
                        "failed",
                        error_code="RUNTIME_INTERRUPTED",
                    ),
                )
            else:
                self._registry.finish(
                    request.request_id,
                    status="cancelled",
                    error_code="CANCELLED",
                    content="".join(content_parts),
                    evidence=evidence,
                    usage=usage,
                )
                self._put(
                    request.request_id,
                    queue,
                    envelope("run.cancelled", run_id, "cancelled", error_code="CANCELLED"),
                )
            raise
        except Exception as exc:  # noqa: BLE001 - provider/session failure, sanitized
            log(
                "run.exception",
                exception=type(exc).__name__,
                request_id=request.request_id,
                error_code="PROVIDER_ERROR",
            )
            self._registry.finish(
                request.request_id,
                status="failed",
                error_code="PROVIDER_ERROR",
                content="".join(content_parts),
                evidence=evidence,
                usage=usage,
            )
            self._put(
                request.request_id,
                queue,
                envelope("run.failed", run_id, "failed", error_code="PROVIDER_ERROR"),
            )
        finally:
            self._put(request.request_id, queue, STREAM_END)

    def _put(self, request_id: str, queue: asyncio.Queue, item: Any) -> None:
        if request_id in self._detached:
            return
        queue.put_nowait(item)

    def _detach(self, request_id: str) -> None:
        self._detached.add(request_id)
        queue = self._queues.pop(request_id, None)
        if queue is not None:
            while True:
                try:
                    queue.get_nowait()
                except asyncio.QueueEmpty:
                    break

    def _cleanup(self, request_id: str) -> None:
        done = self._done.pop(request_id, None)
        if done is not None:
            done.set()
        cancel_task = self._cancels.pop(request_id, None)
        if cancel_task is not None and not cancel_task.done():
            cancel_task.cancel()
        self._tasks.pop(request_id, None)
        self._queues.pop(request_id, None)
        self._aborts.pop(request_id, None)
        self._detached.discard(request_id)

    async def _force_cancel(self, task: asyncio.Task, request_id: str) -> None:
        await asyncio.sleep(self._config.cancel_grace_seconds)
        record = self._registry.get(request_id)
        if record is not None and record.status == "cancelling" and not task.done():
            task.cancel()

    def _log_disconnect(self, request: Any) -> None:
        log(
            "run.client_disconnected",
            request_id=request.request_id,
            trace_id=request.trace_id,
            conversation_id=request.conversation_id,
        )

    @staticmethod
    def _sse(event: dict[str, Any]) -> str:
        payload = json.dumps(event, ensure_ascii=False, separators=(",", ":"))
        return f"event: {event['event_type']}\ndata: {payload}\n\n"


def _terminal_status(event: dict[str, Any]) -> str:
    if event["event_type"] == "run.completed":
        return "completed"
    if event["event_type"] == "run.cancelled":
        return "cancelled"
    status = event.get("status")
    return status if status in {"failed", "timed_out"} else "failed"


def _final_event(event: dict[str, Any], final: RunRecord | None, run_id: str) -> dict[str, Any]:
    if final is not None and final.status == "cancelled" and event["event_type"] != "run.cancelled":
        return envelope(
            "run.cancelled",
            run_id,
            "cancelled",
            error_code=final.error_code or "CANCELLED",
        )
    return event
