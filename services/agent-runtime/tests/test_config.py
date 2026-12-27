from pathlib import Path

from runtime.config import Config

REQUIRED = {
    "AGENT_INTERNAL_TOKEN": "service-token",
    "AGENT_LLM_API_KEY": "llm-key",
    "AGENT_GO_INTERNAL_TOKEN": "go-token",
}
VALID_SCHEMA = '{"type": "object", "properties": {"value": {}}}'


def test_missing_secrets_are_reported_without_values():
    config = Config.from_env({})

    assert config.ready is False
    assert config.problems() == [
        "missing:AGENT_INTERNAL_TOKEN",
        "missing:AGENT_LLM_API_KEY",
        "missing:AGENT_GO_INTERNAL_TOKEN",
    ]


def test_valid_environment_is_ready():
    config = Config.from_env(
        {
            **REQUIRED,
            "AGENT_LLM_MODEL": "deepseek/deepseek-reasoner",
            "AGENT_LLM_API_BASE": "https://api.deepseek.com",
            "AGENT_RUN_TIMEOUT_SECONDS": "45",
            "AGENT_LLM_STREAMING": "false",
            "AGENT_SSE_HEARTBEAT_SECONDS": "3",
            "AGENT_DATA_DIR": "/tmp/runtime-data",
            "AGENT_RUN_REGISTRY_DB": "/tmp/runtime-data/adk_runs.db",
            "AGENT_RUN_RETENTION_SECONDS": "120",
            "AGENT_CANCEL_GRACE_SECONDS": "4",
            "AGENT_RUNTIME_INSTANCE_ID": "instance-test",
        }
    )

    assert config.ready is True
    assert config.llm_model == "deepseek/deepseek-reasoner"
    assert config.llm_api_base == "https://api.deepseek.com"
    assert config.run_timeout_seconds == 45.0
    assert config.sse_heartbeat_seconds == 3.0
    assert config.data_dir == "/tmp/runtime-data"
    assert config.run_registry_path == "/tmp/runtime-data/adk_runs.db"
    assert config.session_db_url == "sqlite+aiosqlite:////tmp/runtime-data/adk_sessions.db"
    assert config.run_retention_seconds == 120.0
    assert config.cancel_grace_seconds == 4.0
    assert config.runtime_instance_id == "instance-test"
    assert config.llm_streaming is False


def test_invalid_numbers_and_flags_keep_defaults_and_block_readiness():
    config = Config.from_env(
        {
            **REQUIRED,
            "AGENT_RUN_TIMEOUT_SECONDS": "not-a-number",
            "AGENT_LLM_MAX_RETRIES": "-1",
            "AGENT_LLM_STREAMING": "sometimes",
        }
    )

    assert config.run_timeout_seconds == 300.0
    assert config.llm_max_retries == 2
    assert config.llm_streaming is True
    assert set(config.problems()) == {
        "invalid:AGENT_RUN_TIMEOUT_SECONDS",
        "invalid:AGENT_LLM_MAX_RETRIES",
        "invalid:AGENT_LLM_STREAMING",
    }
    assert config.ready is False


def test_zero_llm_max_retries_is_accepted_from_env():
    config = Config.from_env({**REQUIRED, "AGENT_LLM_MAX_RETRIES": "0"})

    assert config.llm_max_retries == 0
    assert "invalid:AGENT_LLM_MAX_RETRIES" not in config.problems()
    assert config.ready is True


def test_negative_and_malformed_llm_max_retries_are_rejected():
    for value in ("-1", "not-a-number"):
        config = Config.from_env({**REQUIRED, "AGENT_LLM_MAX_RETRIES": value})

        assert config.llm_max_retries == 2
        assert "invalid:AGENT_LLM_MAX_RETRIES" in config.problems()
        assert config.ready is False


def test_zero_remains_invalid_for_other_numeric_settings():
    config = Config.from_env(
        {
            **REQUIRED,
            "AGENT_LLM_TIMEOUT_SECONDS": "0",
            "AGENT_MAX_MESSAGE_CHARS": "0",
        }
    )

    assert config.llm_timeout_seconds == 30.0
    assert config.max_message_chars == 20000
    assert set(config.problems()) == {
        "invalid:AGENT_LLM_TIMEOUT_SECONDS",
        "invalid:AGENT_MAX_MESSAGE_CHARS",
    }
    assert config.ready is False


def test_defaults_match_canonical_message_limit():
    config = Config.from_env(REQUIRED)

    assert config.max_message_chars == 20000
    assert config.run_timeout_seconds == 300.0
    assert config.sse_heartbeat_seconds == 15.0
    expected_data_dir = str(Path("./data").resolve())
    assert config.data_dir == expected_data_dir
    assert config.run_registry_path == str(Path(expected_data_dir) / "adk_runs.db")
    assert config.run_retention_seconds == 7 * 24 * 3600
    assert config.cancel_grace_seconds == 10.0
    assert config.runtime_instance_id == ""


def test_deepseek_api_key_fallback():
    config = Config.from_env(
        {
            "AGENT_INTERNAL_TOKEN": "service-token",
            "AGENT_GO_INTERNAL_TOKEN": "go-token",
            "DEEPSEEK_API_KEY": "deepseek-key",
        }
    )

    assert config.llm_api_key == "deepseek-key"
    assert config.ready is True


def test_trailing_slash_is_removed_from_go_base_url():
    config = Config.from_env({**REQUIRED, "AGENT_GO_API_BASE_URL": "http://api:8080/"})

    assert config.go_api_base_url == "http://api:8080"


def test_storage_path_must_be_the_canonical_file_under_data_dir():
    config = Config.from_env(
        {
            **REQUIRED,
            "AGENT_DATA_DIR": "/tmp/runtime-data",
            "AGENT_RUN_REGISTRY_DB": "/tmp/other.db",
        }
    )

    assert "invalid:AGENT_RUN_REGISTRY_DB" in config.problems()


def test_in_memory_registry_is_rejected_in_production():
    config = Config.from_env(
        {
            **REQUIRED,
            "AGENT_ENVIRONMENT": "production",
            "AGENT_RUN_REGISTRY_DB": ":memory:",
        }
    )

    assert "invalid:AGENT_RUN_REGISTRY_DB" in config.problems()


def test_persistent_storage_requirement_is_explicit():
    config = Config.from_env({**REQUIRED, "AGENT_REQUIRE_PERSISTENT_STORAGE": "true"})

    assert config.require_persistent_storage is True


def test_contracts_directory_is_part_of_readiness(tmp_path):
    config = Config.from_env({**REQUIRED, "AGENT_CONTRACTS_DIR": str(tmp_path)})

    assert "invalid:AGENT_CONTRACTS_DIR" in config.problems()
    assert config.ready is False

    events = tmp_path / "events"
    events.mkdir()
    request_schema = events / "knowledge-search.request.v1.schema.json"
    response_schema = events / "knowledge-search.response.v1.schema.json"
    request_schema.write_text("{}", encoding="utf-8")
    response_schema.write_text(VALID_SCHEMA, encoding="utf-8")
    config = Config.from_env({**REQUIRED, "AGENT_CONTRACTS_DIR": str(tmp_path)})
    assert "invalid:AGENT_CONTRACTS_DIR" in config.problems()
    assert config.ready is False

    request_schema.write_text("{not-json", encoding="utf-8")
    config = Config.from_env({**REQUIRED, "AGENT_CONTRACTS_DIR": str(tmp_path)})
    assert "invalid:AGENT_CONTRACTS_DIR" in config.problems()
    assert config.ready is False

    request_schema.write_text('{"type": "not-a-json-schema-type"}', encoding="utf-8")
    config = Config.from_env({**REQUIRED, "AGENT_CONTRACTS_DIR": str(tmp_path)})
    assert "invalid:AGENT_CONTRACTS_DIR" in config.problems()
    assert config.ready is False

    request_schema.write_text(VALID_SCHEMA, encoding="utf-8")
    config = Config.from_env({**REQUIRED, "AGENT_CONTRACTS_DIR": str(tmp_path)})

    assert "invalid:AGENT_CONTRACTS_DIR" not in config.problems()
    assert config.agent_contracts_dir == str(tmp_path)
    assert config.ready is True


def test_unreachable_default_contracts_fail_readiness(monkeypatch):
    monkeypatch.setattr("runtime.config.find_contracts_dir", lambda **kwargs: None)
    config = Config.from_env(REQUIRED)

    assert "missing:AGENT_CONTRACTS_DIR" in config.problems()
    assert config.ready is False


def test_vendored_contracts_are_found_without_env():
    config = Config.from_env(REQUIRED)

    assert config.agent_contracts_dir.endswith("services/agent-runtime/packages/contracts")
    assert config.problems() == []
    assert config.ready is True


def test_container_layout_ancestor_walk_finds_baked_contracts(tmp_path):
    from runtime.contracts import find_contracts_dir

    app = tmp_path / "app"
    events = app / "packages" / "contracts" / "events"
    events.mkdir(parents=True)
    (app / "tools").mkdir()
    (events / "knowledge-search.request.v1.schema.json").write_text(VALID_SCHEMA, encoding="utf-8")
    (events / "knowledge-search.response.v1.schema.json").write_text(VALID_SCHEMA, encoding="utf-8")

    resolved = find_contracts_dir(
        module_file=str(app / "tools" / "knowledge.py"),
        configured="",
    )

    assert resolved == app / "packages" / "contracts"
