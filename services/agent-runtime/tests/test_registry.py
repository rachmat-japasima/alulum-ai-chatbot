import os
import sqlite3
import threading

import pytest

import runtime.storage as storage
from runtime.registry import RunRegistry
from runtime.storage import RuntimeStorageError

REQUEST = "req-durable-1"
CONVERSATION = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"
UNIT = "9b1d2c3e-4f5a-6b7c-8d9e-0f1a2b3c4d5e"


def admit(registry, request_id=REQUEST, instance="instance-a"):
    return registry.admit(
        request_id=request_id,
        run_id=f"run-{request_id}",
        session_id=CONVERSATION,
        instance_id=instance,
    )


def test_duplicate_admission_returns_existing_record(tmp_path):
    registry = RunRegistry(str(tmp_path / "runs.db"))
    first, created = admit(registry)
    second, duplicate_created = admit(registry)

    assert created is True
    assert duplicate_created is False
    assert first.run_id == second.run_id
    assert second.status == "accepted"
    registry.close()


def test_terminal_status_and_result_survive_reopen(tmp_path):
    path = str(tmp_path / "runs.db")
    registry = RunRegistry(path)
    admit(registry)
    registry.claim(REQUEST)
    registry.record_event(REQUEST, {"event_type": "message.delta", "content_delta": "final answer"})
    registry.record_event(
        REQUEST,
        {
            "event_type": "message.completed",
            "evidence": [{"source_id": "chunk-1", "document_title": "PPDB"}],
        },
    )
    registry.finish(
        REQUEST,
        status="completed",
        content="final answer",
        evidence=[{"source_id": "chunk-1", "document_title": "PPDB"}],
        usage={"provider": "deepseek", "model": "deepseek/deepseek-chat"},
    )
    registry.close()

    reopened = RunRegistry(path)
    record = reopened.get(REQUEST)

    assert record is not None
    assert record.status == "completed"
    assert record.terminal is True
    assert record.terminal_result() == {
        "content": "final answer",
        "evidence": [{"source_id": "chunk-1", "document_title": "PPDB"}],
        "usage": {"provider": "deepseek", "model": "deepseek/deepseek-chat"},
        "error_code": None,
    }
    reopened.close()


def test_terminal_content_boundaries_are_explicit(tmp_path):
    registry = RunRegistry(str(tmp_path / "runs.db"))

    for request_id, size, expected_error in (
        ("req-below", 199_999, None),
        ("req-exact", 200_000, None),
        ("req-above", 200_001, "OUTPUT_TRUNCATED"),
    ):
        admit(registry, request_id=request_id)
        registry.claim(request_id)
        registry.finish(request_id, status="completed", content="x" * size)
        record = registry.get(request_id)
        assert record is not None
        assert len(record.content) <= 200_000
        assert record.error_code == expected_error
        if expected_error:
            assert record.content.endswith("[response truncated at 200000 characters]")
        else:
            assert record.content == "x" * size

    registry.close()


def test_active_run_becomes_interrupted_after_restart_and_keeps_partial(tmp_path):
    path = str(tmp_path / "runs.db")
    registry = RunRegistry(path)
    admit(registry, instance="old-instance")
    registry.claim(REQUEST)
    registry.record_event(REQUEST, {"event_type": "message.delta", "content_delta": "partial "})
    registry.close()

    reopened = RunRegistry(path)
    interrupted = reopened.reconcile("new-instance")
    record = reopened.get(REQUEST)

    assert interrupted == 1
    assert record is not None
    assert record.status == "interrupted"
    assert record.content == "partial "
    assert record.error_code == "RUNTIME_INTERRUPTED"
    assert record.terminal_result()["content"] == "partial "
    reopened.close()


def test_cancel_before_admission_creates_tombstone_and_blocks_late_admit(tmp_path):
    path = str(tmp_path / "runs.db")
    registry = RunRegistry(path)
    tombstone, outcome = registry.cancel(REQUEST)

    assert outcome == "tombstone"
    assert tombstone.status == "cancelled"
    assert tombstone.cancel_requested is True
    assert tombstone.error_code == "ABANDONED_BEFORE_START"

    late_record, created = admit(registry)

    assert created is False
    assert late_record.status == "cancelled"
    assert late_record.error_code == "ABANDONED_BEFORE_START"
    registry.close()

    reopened = RunRegistry(path)
    durable_tombstone = reopened.get(REQUEST)
    late_after_restart, created_after_restart = admit(reopened)
    assert durable_tombstone.status == "cancelled"
    assert durable_tombstone.error_code == "ABANDONED_BEFORE_START"
    assert created_after_restart is False
    assert late_after_restart.status == "cancelled"
    reopened.close()


def test_cancel_is_idempotent_and_cancellation_wins_over_completion(tmp_path):
    registry = RunRegistry(str(tmp_path / "runs.db"))
    admit(registry)
    registry.claim(REQUEST)

    cancelling, first_outcome = registry.cancel(REQUEST)
    cancelling_again, second_outcome = registry.cancel(REQUEST)
    assert first_outcome == "active"
    assert second_outcome == "active"
    assert cancelling.status == "cancelling"
    assert cancelling_again.status == "cancelling"

    final = registry.finish(REQUEST, status="completed", content="late result")
    terminal_again = registry.finish(REQUEST, status="failed", error_code="LATE")
    assert final.status == "cancelled"
    assert final.error_code == "CANCELLED"
    assert terminal_again.status == "cancelled"
    assert terminal_again.error_code == "CANCELLED"

    terminal_cancel, outcome = registry.cancel(REQUEST)
    assert outcome == "terminal"
    assert terminal_cancel.status == "cancelled"
    registry.close()


def test_delayed_events_after_terminal_are_ignored(tmp_path):
    registry = RunRegistry(str(tmp_path / "runs.db"))
    admit(registry)
    registry.claim(REQUEST)
    registry.finish(REQUEST, status="completed", content="answer")

    registry.record_event(REQUEST, {"event_type": "message.delta", "content_delta": " stale"})
    registry.record_event(REQUEST, {"event_type": "run.failed", "error_code": "STALE"})
    record = registry.get(REQUEST)

    assert record.status == "completed"
    assert record.content == "answer"
    assert record.error_code is None
    registry.close()


def test_shutdown_interruption_preserves_partial_and_survives_restart(tmp_path):
    path = str(tmp_path / "runs.db")
    registry = RunRegistry(path)
    admit(registry, instance="shutdown-instance")
    registry.claim(REQUEST)
    registry.record_event(
        REQUEST, {"event_type": "message.delta", "content_delta": "durable partial"}
    )

    interrupted = registry.interrupt_instance("shutdown-instance")
    record = registry.get(REQUEST)
    assert interrupted == 1
    assert record.status == "interrupted"
    assert record.content == "durable partial"
    assert record.error_code == "RUNTIME_INTERRUPTED"
    registry.close()

    reopened = RunRegistry(path)
    reopened.reconcile("new-instance")
    after_restart = reopened.get(REQUEST)
    assert after_restart.status == "interrupted"
    assert after_restart.content == "durable partial"
    assert after_restart.error_code == "RUNTIME_INTERRUPTED"
    reopened.close()


def test_terminal_states_remain_distinct(tmp_path):
    registry = RunRegistry(str(tmp_path / "runs.db"))
    cases = [
        ("req-completed", "completed", None),
        ("req-failed", "failed", "PROVIDER_ERROR"),
        ("req-cancelled", "cancelled", "CANCELLED"),
        ("req-timeout", "timed_out", "TIMEOUT"),
        ("req-interrupted", "interrupted", "RUNTIME_INTERRUPTED"),
    ]
    for request_id, status, code in cases:
        admit(registry, request_id=request_id)
        registry.claim(request_id)
        registry.finish(request_id, status=status, error_code=code, content="answer")
        record = registry.get(request_id)
        assert record is not None
        assert record.status == status
        assert record.error_code == code
    registry.close()


def test_concurrent_admission_has_one_winner(tmp_path):
    registry = RunRegistry(str(tmp_path / "runs.db"))
    barrier = threading.Barrier(2)
    created_results = []

    def worker():
        barrier.wait()
        _record, created = admit(registry)
        created_results.append(created)

    threads = [threading.Thread(target=worker) for _ in range(2)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()

    assert sorted(created_results) == [False, True]
    registry.close()


def test_concurrent_admission_and_cancel_leave_consistent_state(tmp_path):
    registry = RunRegistry(str(tmp_path / "runs.db"))
    barrier = threading.Barrier(2)
    outcomes = []

    def admit_worker():
        barrier.wait()
        record, created = admit(registry)
        outcomes.append(("admit", created, record.status))

    def cancel_worker():
        barrier.wait()
        record, outcome = registry.cancel(REQUEST)
        outcomes.append(("cancel", outcome, record.status))

    threads = [
        threading.Thread(target=admit_worker),
        threading.Thread(target=cancel_worker),
    ]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()

    record = registry.get(REQUEST)
    assert record is not None
    assert record.status in {"cancelling", "cancelled"}
    assert len(outcomes) == 2
    registry.close()


def test_registry_uses_wal_and_durable_files_under_data_dir(tmp_path):
    data_dir = tmp_path / "persistent"
    database = data_dir / "adk_runs.db"
    registry = RunRegistry(
        str(database),
        data_dir=str(data_dir),
        require_persistent_storage=False,
    )
    admit(registry)
    registry.claim(REQUEST)
    registry.finish(REQUEST, status="completed", content="durable answer")

    connection = sqlite3.connect(database)
    assert connection.execute("PRAGMA journal_mode").fetchone()[0] == "wal"
    assert connection.execute("PRAGMA integrity_check").fetchone()[0] == "ok"
    connection.close()
    assert {path.parent for path in data_dir.iterdir()} == {data_dir}
    assert os.stat(database).st_mode & 0o777 == 0o600
    registry.close()

    reopened = RunRegistry(
        str(database),
        data_dir=str(data_dir),
        require_persistent_storage=False,
    )
    record = reopened.get(REQUEST)
    assert record is not None
    assert record.status == "completed"
    assert record.content == "durable answer"
    reopened.close()


def test_registry_rejects_noncanonical_or_directory_path(tmp_path):
    with pytest.raises(RuntimeStorageError, match="run registry must be"):
        RunRegistry(
            str(tmp_path / "other.db"),
            data_dir=str(tmp_path),
            require_persistent_storage=False,
        )

    database_directory = tmp_path / "adk_runs.db"
    database_directory.mkdir()
    with pytest.raises(RuntimeStorageError, match="cannot open run registry"):
        RunRegistry(
            str(database_directory),
            data_dir=str(tmp_path),
            require_persistent_storage=False,
        )


def test_registry_creation_and_read_only_fail_closed(tmp_path, monkeypatch):
    data_dir = tmp_path / "created" / "nested"
    registry = RunRegistry(
        str(data_dir / "adk_runs.db"),
        data_dir=str(data_dir),
        require_persistent_storage=False,
    )
    registry.close()
    assert data_dir.is_dir()

    monkeypatch.setattr(storage.os.path, "ismount", lambda _path: False)
    with pytest.raises(RuntimeStorageError, match="not a persistent mount"):
        RunRegistry(
            str(data_dir / "adk_runs.db"),
            data_dir=str(data_dir),
            require_persistent_storage=True,
        )

    monkeypatch.setattr(storage.os.path, "ismount", lambda _path: True)
    data_dir.chmod(0o500)
    try:
        with pytest.raises(RuntimeStorageError, match="not writable"):
            RunRegistry(
                str(data_dir / "adk_runs.db"),
                data_dir=str(data_dir),
                require_persistent_storage=True,
            )
    finally:
        data_dir.chmod(0o700)


def test_in_memory_registry_remains_supported_for_isolated_tests():
    registry = RunRegistry(":memory:")
    record, created = admit(registry)
    assert created is True
    assert record.status == "accepted"
    registry.close()
