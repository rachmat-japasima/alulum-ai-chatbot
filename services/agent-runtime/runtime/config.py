"""Environment-backed runtime configuration.

Secrets are read from the environment only. Missing or invalid values do not
crash the process: readiness reports 503 and run endpoints refuse to execute.
That keeps container health checks meaningful instead of a restart loop.
"""

from __future__ import annotations

import os
from collections.abc import Mapping
from dataclasses import dataclass, field
from pathlib import Path

from runtime.contracts import ContractsUnavailable, find_contracts_dir

TRUE_VALUES = {"1", "true", "yes", "on"}
FALSE_VALUES = {"0", "false", "no", "off"}
REGISTRY_FILENAME = "adk_runs.db"


def _default_contracts_dir() -> str:
    try:
        directory = find_contracts_dir(configured="")
    except ContractsUnavailable:
        return ""
    return str(directory) if directory is not None else ""


@dataclass(frozen=True)
class Config:
    environment: str = "development"
    internal_token: str = ""
    llm_api_key: str = ""
    llm_model: str = "deepseek/deepseek-chat"
    llm_api_base: str | None = None
    llm_timeout_seconds: float = 30.0
    llm_max_retries: int = 2
    llm_streaming: bool = True
    run_timeout_seconds: float = 300.0
    tool_timeout_seconds: float = 10.0
    sse_heartbeat_seconds: float = 15.0
    data_dir: str = "./data"
    run_registry_path: str = "./data/adk_runs.db"
    require_persistent_storage: bool = False
    run_retention_seconds: float = 7 * 24 * 3600
    cancel_grace_seconds: float = 10.0
    runtime_instance_id: str = ""
    max_message_chars: int = 20000
    go_api_base_url: str = "http://api:8080"
    go_internal_token: str = ""
    session_db_url: str = "sqlite+aiosqlite:///./data/adk_sessions.db"
    agent_contracts_dir: str = field(default_factory=_default_contracts_dir)
    log_level: str = "INFO"
    invalid: tuple[str, ...] = field(default=())

    @classmethod
    def from_env(cls, env: Mapping[str, str] | None = None) -> Config:
        source = os.environ if env is None else env
        invalid: list[str] = []

        def text(name: str, default: str = "") -> str:
            return (source.get(name) or default).strip()

        def number(name: str, default: float, cast, *, allow_zero: bool = False) -> float | int:
            raw = text(name)
            if not raw:
                return default
            try:
                value = cast(raw)
            except ValueError:
                invalid.append(f"invalid:{name}")
                return default
            if value < 0 or (value == 0 and not allow_zero):
                invalid.append(f"invalid:{name}")
                return default
            return value

        def flag(name: str, default: bool) -> bool:
            raw = text(name).lower()
            if not raw:
                return default
            if raw in TRUE_VALUES:
                return True
            if raw in FALSE_VALUES:
                return False
            invalid.append(f"invalid:{name}")
            return default

        llm_api_base = text("AGENT_LLM_API_BASE") or None
        data_dir = Path(text("AGENT_DATA_DIR", "./data")).expanduser().resolve()
        registry_value = text("AGENT_RUN_REGISTRY_DB")
        if registry_value == ":memory:":
            registry_path = registry_value
        else:
            registry_path_obj = Path(registry_value or REGISTRY_FILENAME).expanduser()
            if not registry_path_obj.is_absolute():
                registry_path_obj = data_dir / registry_path_obj
            registry_path_obj = registry_path_obj.resolve()
            if registry_path_obj.name != REGISTRY_FILENAME or registry_path_obj.parent != data_dir:
                invalid.append("invalid:AGENT_RUN_REGISTRY_DB")
            registry_path = str(registry_path_obj)
        require_persistent_storage = flag("AGENT_REQUIRE_PERSISTENT_STORAGE", False)
        if registry_path == ":memory:" and (
            require_persistent_storage
            or text("AGENT_ENVIRONMENT", "development") not in {"development", "test"}
        ):
            invalid.append("invalid:AGENT_RUN_REGISTRY_DB")
        default_session_url = f"sqlite+aiosqlite:///{data_dir / 'adk_sessions.db'}"
        configured_contracts = text("AGENT_CONTRACTS_DIR")
        try:
            resolved_contracts = find_contracts_dir(configured=configured_contracts)
        except ContractsUnavailable:
            resolved_contracts = None
        if configured_contracts:
            # Preserve the configured path so problems() reports it invalid,
            # rather than pretending it was unset.
            agent_contracts_dir = (
                str(resolved_contracts) if resolved_contracts else configured_contracts
            )
        else:
            agent_contracts_dir = str(resolved_contracts) if resolved_contracts else ""
        return cls(
            environment=text("AGENT_ENVIRONMENT", "development"),
            internal_token=text("AGENT_INTERNAL_TOKEN"),
            llm_api_key=text("AGENT_LLM_API_KEY") or text("DEEPSEEK_API_KEY"),
            llm_model=text("AGENT_LLM_MODEL", "deepseek/deepseek-chat"),
            llm_api_base=llm_api_base,
            llm_timeout_seconds=number("AGENT_LLM_TIMEOUT_SECONDS", 30.0, float),
            llm_max_retries=number("AGENT_LLM_MAX_RETRIES", 2, int, allow_zero=True),
            llm_streaming=flag("AGENT_LLM_STREAMING", True),
            run_timeout_seconds=number("AGENT_RUN_TIMEOUT_SECONDS", 300.0, float),
            tool_timeout_seconds=number("AGENT_TOOL_TIMEOUT_SECONDS", 10.0, float),
            sse_heartbeat_seconds=number("AGENT_SSE_HEARTBEAT_SECONDS", 15.0, float),
            data_dir=str(data_dir),
            run_registry_path=registry_path,
            require_persistent_storage=require_persistent_storage,
            run_retention_seconds=number("AGENT_RUN_RETENTION_SECONDS", 7 * 24 * 3600, float),
            cancel_grace_seconds=number("AGENT_CANCEL_GRACE_SECONDS", 10.0, float),
            runtime_instance_id=text("AGENT_RUNTIME_INSTANCE_ID"),
            max_message_chars=number("AGENT_MAX_MESSAGE_CHARS", 20000, int),
            go_api_base_url=text("AGENT_GO_API_BASE_URL", "http://api:8080").rstrip("/"),
            go_internal_token=text("AGENT_GO_INTERNAL_TOKEN"),
            session_db_url=text("AGENT_SESSION_DB_URL", default_session_url),
            agent_contracts_dir=agent_contracts_dir,
            log_level=text("AGENT_LOG_LEVEL", "INFO").upper(),
            invalid=tuple(invalid),
        )

    def problems(self) -> list[str]:
        """Return configuration problems. Names only, never values."""
        required = {
            "AGENT_INTERNAL_TOKEN": self.internal_token,
            "AGENT_LLM_API_KEY": self.llm_api_key,
            "AGENT_GO_INTERNAL_TOKEN": self.go_internal_token,
        }
        missing = [f"missing:{name}" for name, value in required.items() if not value]
        invalid = list(self.invalid)
        if not self.agent_contracts_dir:
            missing.append("missing:AGENT_CONTRACTS_DIR")
        else:
            try:
                contracts_ok = find_contracts_dir(configured=self.agent_contracts_dir) is not None
            except ContractsUnavailable:
                contracts_ok = False
            if not contracts_ok:
                invalid.append("invalid:AGENT_CONTRACTS_DIR")
        return [*missing, *invalid]

    @property
    def ready(self) -> bool:
        return not self.problems()
