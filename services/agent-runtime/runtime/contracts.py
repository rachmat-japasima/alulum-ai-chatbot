"""Required canonical contract schema resolution.

The Go backend owns ``packages/contracts``. This runtime must never silently
skip validation because the knowledge search schemas are absent: startup
readiness and the tool both fail closed unless a directory with both required
schemas is reachable.
"""

from __future__ import annotations

import json
import os
from pathlib import Path
from typing import Any

REQUEST_SCHEMA = "knowledge-search.request.v1.schema.json"
RESPONSE_SCHEMA = "knowledge-search.response.v1.schema.json"
REQUIRED_SCHEMAS = (REQUEST_SCHEMA, RESPONSE_SCHEMA)
CONTRACTS_SUBDIR = Path("packages") / "contracts"


class ContractsUnavailable(RuntimeError):
    """Raised when required contracts are configured but missing or unreachable."""


def _valid_schema(path: Path) -> bool:
    try:
        schema: Any = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return False
    return (
        isinstance(schema, dict)
        and schema.get("type") == "object"
        and isinstance(schema.get("properties"), dict)
        and bool(schema["properties"])
    )


def has_required_schemas(directory: Path) -> bool:
    return all(_valid_schema(directory / "events" / name) for name in REQUIRED_SCHEMAS)


def find_contracts_dir(
    *,
    module_file: str | None = None,
    configured: str | None = None,
) -> Path | None:
    """Resolve the contracts root.

    An explicit ``configured`` path (or ``AGENT_CONTRACTS_DIR``) must contain
    both required knowledge search schemas or fail loudly. Otherwise walk
    ancestors of ``module_file`` looking for the repository default
    ``packages/contracts``; return None only when that default is unreachable,
    which readiness reports as missing instead of skipping validation.
    """

    if configured is None:
        configured = os.environ.get("AGENT_CONTRACTS_DIR", "")
    configured = configured.strip()
    if configured:
        candidate = Path(configured)
        if has_required_schemas(candidate):
            return candidate
        missing = [
            name for name in REQUIRED_SCHEMAS if not (candidate / "events" / name).is_file()
        ]
        if missing:
            raise ContractsUnavailable(
                f"AGENT_CONTRACTS_DIR is missing required knowledge search schemas "
                f"({', '.join(missing)}): {configured}"
            )
        raise ContractsUnavailable(
            f"AGENT_CONTRACTS_DIR has invalid required knowledge search schemas "
            f"({', '.join(REQUIRED_SCHEMAS)}): {configured}"
        )

    start = Path(module_file or __file__).resolve()
    for parent in start.parents:
        candidate = parent / CONTRACTS_SUBDIR
        if has_required_schemas(candidate):
            return candidate
    return None


def require_contracts_dir(
    *,
    module_file: str | None = None,
    configured: str | None = None,
) -> Path:
    """Return a contracts root that contains every required schema."""

    directory = find_contracts_dir(module_file=module_file, configured=configured)
    if directory is None:
        raise ContractsUnavailable(
            "required knowledge search contract schemas are unreachable; set "
            "AGENT_CONTRACTS_DIR to a directory containing "
            "events/knowledge-search.request.v1.schema.json and "
            "events/knowledge-search.response.v1.schema.json"
        )
    return directory
