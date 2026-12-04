"""Durable ADK run registry.

One record per Go ``request_id``. SQLite is the one-replica MVP store approved
by P8.3; records survive process/container restart when the DB file is on a
persistent volume. Terminal states are immutable, and cancellation tombstones
reject late admissions.
"""

from __future__ import annotations

import json
import os
import sqlite3
import threading
import uuid
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

from runtime.storage import RuntimeStorageError, prepare_registry_storage

CONTROL_VERSION = "1"
MAX_RESULT_CHARS = 200_000
TRUNCATION_MARKER = "\n\n[response truncated at 200000 characters]"

ACTIVE_STATUSES = ("accepted", "running", "cancelling")
TERMINAL_STATUSES = ("completed", "failed", "cancelled", "timed_out", "interrupted")
TERMINAL_STATUS_SET = frozenset(TERMINAL_STATUSES)


def _now() -> str:
    return datetime.now(UTC).isoformat()


def _later(seconds: float) -> str:
    return (datetime.now(UTC) + timedelta(seconds=seconds)).isoformat()


@dataclass(frozen=True)
class RunRecord:
    request_id: str
    run_id: str
    session_id: str
    instance_id: str
    status: str
    cancel_requested: bool
    content: str
    evidence: list[dict[str, Any]]
    usage: dict[str, Any] | None
    error_code: str | None
    created_at: str
    updated_at: str
    retention_until: str | None

    @property
    def terminal(self) -> bool:
        return self.status in TERMINAL_STATUS_SET

    def terminal_result(self) -> dict[str, Any] | None:
        if not self.terminal:
            return None
        return {
            "content": self.content,
            "evidence": self.evidence,
            "usage": self.usage,
            "error_code": self.error_code,
        }

    def snapshot(self) -> dict[str, Any]:
        snapshot: dict[str, Any] = {
            "control_version": CONTROL_VERSION,
            "request_id": self.request_id,
            "run_id": self.run_id,
            "session_id": self.session_id,
            "status": self.status,
            "cancel_requested": self.cancel_requested,
            "updated_at": self.updated_at,
        }
        result = self.terminal_result()
        if result is not None:
            snapshot["terminal_result"] = result
        return snapshot


class RunRegistry:
    def __init__(
        self,
        path: str,
        *,
        retention_seconds: float = 7 * 24 * 3600,
        max_result_chars: int = MAX_RESULT_CHARS,
        data_dir: str | None = None,
        require_persistent_storage: bool = False,
    ) -> None:
        self._retention_seconds = retention_seconds
        self._max_result_chars = max_result_chars
        self._lock = threading.RLock()
        storage_path, _ = prepare_registry_storage(
            path,
            data_dir=data_dir or str(Path(path).parent if path != ":memory:" else "."),
            require_persistent=require_persistent_storage,
            enforce_canonical_name=data_dir is not None,
        )
        try:
            self._conn = sqlite3.connect(
                str(storage_path) if storage_path is not None else path,
                timeout=5.0,
                check_same_thread=False,
                isolation_level=None,
            )
            self._conn.execute("PRAGMA busy_timeout = 5000")
            if storage_path is not None:
                journal_mode = self._conn.execute("PRAGMA journal_mode = WAL").fetchone()
                if journal_mode is None or journal_mode[0].lower() != "wal":
                    raise RuntimeStorageError("SQLite registry could not enable WAL mode")
                self._conn.execute("PRAGMA synchronous = FULL")
                self._conn.execute("PRAGMA wal_autocheckpoint = 1000")
            self._conn.execute(
                """
                CREATE TABLE IF NOT EXISTS agent_runtime_runs (
                    request_id TEXT PRIMARY KEY,
                    run_id TEXT NOT NULL,
                    session_id TEXT NOT NULL,
                    instance_id TEXT NOT NULL,
                    status TEXT NOT NULL,
                    cancel_requested INTEGER NOT NULL DEFAULT 0,
                    content TEXT NOT NULL DEFAULT '',
                    evidence TEXT NOT NULL DEFAULT '[]',
                    usage TEXT NOT NULL DEFAULT 'null',
                    error_code TEXT,
                    created_at TEXT NOT NULL,
                    updated_at TEXT NOT NULL,
                    retention_until TEXT
                )
                """
            )
            self._conn.execute(
                "CREATE INDEX IF NOT EXISTS agent_runtime_runs_status_idx "
                "ON agent_runtime_runs (status, updated_at)"
            )
            if storage_path is not None:
                os.chmod(storage_path, 0o600)
        except sqlite3.Error as exc:
            if hasattr(self, "_conn"):
                self._conn.close()
            raise RuntimeStorageError(f"cannot open run registry at {path}: {exc}") from exc
        except OSError as exc:
            if hasattr(self, "_conn"):
                self._conn.close()
            raise RuntimeStorageError(f"cannot secure run registry at {path}: {exc}") from exc
        except Exception:
            if hasattr(self, "_conn"):
                self._conn.close()
            raise

    def close(self) -> None:
        with self._lock:
            self._conn.close()

    # -- admission ---------------------------------------------------------

    def admit(
        self,
        *,
        request_id: str,
        run_id: str,
        session_id: str,
        instance_id: str,
    ) -> tuple[RunRecord, bool]:
        """Reserve request_id once. Returns (record, created)."""
        with self._lock:
            self._conn.execute("BEGIN IMMEDIATE")
            try:
                row = self._select(request_id)
                if row is not None:
                    self._conn.execute("COMMIT")
                    return row, False
                stamp = _now()
                self._conn.execute(
                    """
                    INSERT INTO agent_runtime_runs
                        (request_id, run_id, session_id, instance_id, status,
                         cancel_requested, content, evidence, usage, error_code,
                         created_at, updated_at, retention_until)
                    VALUES (?, ?, ?, ?, 'accepted', 0, '', '[]', 'null', NULL, ?, ?, NULL)
                    """,
                    (request_id, run_id, session_id, instance_id, stamp, stamp),
                )
                self._conn.execute("COMMIT")
            except Exception:
                self._conn.execute("ROLLBACK")
                raise
            row = self._select(request_id)
            assert row is not None
            return row, True

    def claim(self, request_id: str) -> RunRecord | None:
        """Move accepted -> running unless a cancel arrived first."""
        with self._lock:
            self._conn.execute(
                """
                UPDATE agent_runtime_runs
                SET status = 'running', updated_at = ?
                WHERE request_id = ? AND status = 'accepted' AND cancel_requested = 0
                """,
                (_now(), request_id),
            )
            return self._select(request_id)

    # -- execution state ---------------------------------------------------

    def record_event(self, request_id: str, event: dict[str, Any]) -> RunRecord | None:
        """Persist safe progress; ignore events after a terminal state."""
        with self._lock:
            row = self._select(request_id)
            if row is None or row.terminal:
                return row
            content = row.content
            evidence = list(row.evidence)
            usage = row.usage
            error_code = row.error_code
            event_type = event.get("event_type")
            if event_type == "message.delta":
                delta = event.get("content_delta")
                if isinstance(delta, str):
                    content, truncated = _bound_content(content + delta, self._max_result_chars)
                    if truncated and not error_code:
                        error_code = "OUTPUT_TRUNCATED"
            elif event_type == "message.completed":
                evidence = _merge_evidence(evidence, event.get("evidence"))
            elif event_type == "run.completed":
                if isinstance(event.get("usage"), dict):
                    usage = event["usage"]
            elif event_type in {"run.failed", "run.cancelled"}:
                code = event.get("error_code")
                if isinstance(code, str):
                    error_code = code[:80]
            self._update(
                request_id,
                content=content,
                evidence=evidence,
                usage=usage,
                error_code=error_code,
                updated_at=_now(),
            )
            return self._select(request_id)

    def finish(
        self,
        request_id: str,
        *,
        status: str,
        error_code: str | None = None,
        content: str | None = None,
        evidence: list[dict[str, Any]] | None = None,
        usage: dict[str, Any] | None = None,
        force: bool = False,
    ) -> RunRecord | None:
        """Commit one terminal state. A cancellation request wins over success."""
        with self._lock:
            row = self._select(request_id)
            if row is None:
                return None
            if row.terminal:
                return row
            final_status = status
            final_error = error_code
            if row.cancel_requested and not force and final_status != "cancelled":
                final_status, final_error = "cancelled", "CANCELLED"
            if final_status == "interrupted" and not final_error:
                final_error = "RUNTIME_INTERRUPTED"
            bounded_content, truncated = _bound_content(
                content if content is not None else row.content,
                self._max_result_chars,
            )
            if truncated and not final_error:
                final_error = "OUTPUT_TRUNCATED"
            self._update(
                request_id,
                status=final_status,
                content=bounded_content,
                evidence=evidence if evidence is not None else row.evidence,
                usage=usage if usage is not None else row.usage,
                error_code=final_error[:80] if final_error else None,
                updated_at=_now(),
                retention_until=_later(self._retention_seconds),
            )
            return self._select(request_id)

    def cancel(self, request_id: str) -> tuple[RunRecord, str]:
        """Idempotent cancel. Returns (record, 'tombstone'|'active'|'terminal')."""
        with self._lock:
            row = self._select(request_id)
            if row is None:
                stamp = _now()
                run_id = uuid.uuid4().hex
                self._conn.execute(
                    """
                    INSERT INTO agent_runtime_runs
                        (request_id, run_id, session_id, instance_id, status,
                         cancel_requested, content, evidence, usage, error_code,
                         created_at, updated_at, retention_until)
                    VALUES (?, ?, '', '', 'cancelled', 1, '', '[]', 'null',
                            'ABANDONED_BEFORE_START', ?, ?, ?)
                    """,
                    (request_id, run_id, stamp, stamp, _later(self._retention_seconds)),
                )
                return self._require(request_id), "tombstone"
            if row.terminal:
                return row, "terminal"
            self._update(
                request_id,
                status="cancelling",
                cancel_requested=1,
                updated_at=_now(),
            )
            return self._require(request_id), "active"

    # -- restart reconciliation -------------------------------------------

    def reconcile(self, instance_id: str) -> int:
        """Mark active records from a previous process as interrupted."""
        with self._lock:
            stamp = _now()
            retention = _later(self._retention_seconds)
            cursor = self._conn.execute(
                """
                UPDATE agent_runtime_runs
                SET status = 'interrupted',
                    error_code = COALESCE(error_code, 'RUNTIME_INTERRUPTED'),
                    retention_until = ?, updated_at = ?
                WHERE status IN ('accepted', 'running', 'cancelling')
                  AND instance_id != ?
                """,
                (retention, stamp, instance_id),
            )
            self._prune_locked(stamp)
            return cursor.rowcount

    def interrupt_instance(self, instance_id: str) -> int:
        """Mark this process's still-active records interrupted on shutdown."""
        with self._lock:
            stamp = _now()
            retention = _later(self._retention_seconds)
            cursor = self._conn.execute(
                """
                UPDATE agent_runtime_runs
                SET status = 'interrupted',
                    error_code = COALESCE(error_code, 'RUNTIME_INTERRUPTED'),
                    retention_until = ?, updated_at = ?
                WHERE status IN ('accepted', 'running', 'cancelling')
                  AND instance_id = ?
                """,
                (retention, stamp, instance_id),
            )
            return cursor.rowcount

    # -- reads -------------------------------------------------------------

    def get(self, request_id: str) -> RunRecord | None:
        with self._lock:
            row = self._select(request_id)
            if row is None:
                return None
            if row.terminal and row.retention_until and row.retention_until < _now():
                self._conn.execute(
                    "DELETE FROM agent_runtime_runs WHERE request_id = ?", (request_id,)
                )
                return None
            return row

    # -- internals ---------------------------------------------------------

    def _select(self, request_id: str) -> RunRecord | None:
        cursor = self._conn.execute(
            "SELECT * FROM agent_runtime_runs WHERE request_id = ?", (request_id,)
        )
        row = cursor.fetchone()
        if row is None:
            return None
        columns = [description[0] for description in cursor.description]
        return _to_record(dict(zip(columns, row, strict=True)))

    def _require(self, request_id: str) -> RunRecord:
        row = self._select(request_id)
        assert row is not None
        return row

    def _update(self, request_id: str, **fields: Any) -> None:
        columns = []
        values = []
        for key, value in fields.items():
            columns.append(f"{key} = ?")
            if key in {"evidence", "usage"}:
                values.append(json.dumps(value, ensure_ascii=False))
            elif key == "cancel_requested":
                values.append(1 if value else 0)
            else:
                values.append(value)
        values.append(request_id)
        self._conn.execute(
            f"UPDATE agent_runtime_runs SET {', '.join(columns)} WHERE request_id = ?",
            values,
        )

    def _prune_locked(self, now: str) -> None:
        self._conn.execute(
            "DELETE FROM agent_runtime_runs "
            "WHERE status IN ('completed','failed','cancelled','timed_out','interrupted') "
            "AND retention_until IS NOT NULL AND retention_until < ?",
            (now,),
        )


def _bound_content(value: str, max_chars: int) -> tuple[str, bool]:
    if len(value) <= max_chars:
        return value, False
    marker = TRUNCATION_MARKER
    if len(marker) >= max_chars:
        return value[:max_chars], True
    return value[: max_chars - len(marker)] + marker, True


def _to_record(row: dict[str, Any]) -> RunRecord:
    evidence = row.get("evidence") or "[]"
    usage = row.get("usage") or "null"
    try:
        parsed_evidence = json.loads(evidence)
    except (TypeError, ValueError):
        parsed_evidence = []
    if not isinstance(parsed_evidence, list):
        parsed_evidence = []
    try:
        parsed_usage = json.loads(usage)
    except (TypeError, ValueError):
        parsed_usage = None
    if not isinstance(parsed_usage, dict):
        parsed_usage = None
    return RunRecord(
        request_id=row["request_id"],
        run_id=row["run_id"],
        session_id=row["session_id"],
        instance_id=row["instance_id"],
        status=row["status"],
        cancel_requested=bool(row["cancel_requested"]),
        content=row["content"] or "",
        evidence=parsed_evidence,
        usage=parsed_usage,
        error_code=row["error_code"],
        created_at=row["created_at"],
        updated_at=row["updated_at"],
        retention_until=row["retention_until"],
    )


def _merge_evidence(existing: list[dict[str, Any]], incoming: Any) -> list[dict[str, Any]]:
    if not isinstance(incoming, list):
        return existing
    merged = {item.get("source_id"): item for item in existing if isinstance(item, dict)}
    for item in incoming:
        if isinstance(item, dict) and item.get("source_id"):
            merged.setdefault(item["source_id"], item)
    return list(merged.values())
