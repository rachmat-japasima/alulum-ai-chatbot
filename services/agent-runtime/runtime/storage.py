"""Persistence requirements for the single-replica runtime data directory."""

from __future__ import annotations

import os
import tempfile
from pathlib import Path

from runtime.config import REGISTRY_FILENAME


class RuntimeStorageError(RuntimeError):
    """Raised when the configured durable registry location is unusable."""


def prepare_registry_storage(
    registry_path: str,
    *,
    data_dir: str,
    require_persistent: bool,
    enforce_canonical_name: bool = True,
) -> tuple[Path | None, Path]:
    root = Path(data_dir).expanduser().resolve()
    if registry_path == ":memory:":
        return None, root

    database = Path(registry_path).expanduser().resolve()
    if enforce_canonical_name and (database.name != REGISTRY_FILENAME or database.parent != root):
        raise RuntimeStorageError(
            f"run registry must be {root / REGISTRY_FILENAME}, got {database}"
        )

    try:
        root.mkdir(mode=0o700, parents=True, exist_ok=True)
    except OSError as exc:
        raise RuntimeStorageError(f"cannot create runtime data directory {root}: {exc}") from exc
    if not root.is_dir():
        raise RuntimeStorageError(f"runtime data path is not a directory: {root}")
    if require_persistent and not os.path.ismount(root):
        raise RuntimeStorageError(f"runtime data directory is not a persistent mount: {root}")

    try:
        with tempfile.NamedTemporaryFile(prefix=".storage-probe-", dir=root):
            pass
    except OSError as exc:
        raise RuntimeStorageError(f"runtime data directory is not writable: {root}: {exc}") from exc
    return database, root
