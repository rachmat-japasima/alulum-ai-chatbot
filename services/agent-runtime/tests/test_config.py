from runtime.config import Config

REQUIRED = {
    "AGENT_INTERNAL_TOKEN": "service-token",
    "AGENT_LLM_API_KEY": "llm-key",
    "AGENT_GO_INTERNAL_TOKEN": "go-token",
}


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
            "AGENT_IDEMPOTENCY_TTL_SECONDS": "120",
            "AGENT_SSE_HEARTBEAT_SECONDS": "3",
        }
    )

    assert config.ready is True
    assert config.llm_model == "deepseek/deepseek-reasoner"
    assert config.llm_api_base == "https://api.deepseek.com"
    assert config.run_timeout_seconds == 45.0
    assert config.idempotency_ttl_seconds == 120.0
    assert config.sse_heartbeat_seconds == 3.0
    assert config.llm_streaming is False


def test_invalid_numbers_and_flags_keep_defaults_and_block_readiness():
    config = Config.from_env(
        {
            **REQUIRED,
            "AGENT_RUN_TIMEOUT_SECONDS": "not-a-number",
            "AGENT_LLM_MAX_RETRIES": "0",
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


def test_defaults_match_canonical_message_limit():
    config = Config.from_env(REQUIRED)

    assert config.max_message_chars == 20000
    assert config.run_timeout_seconds == 300.0
    assert config.idempotency_ttl_seconds == 600.0
    assert config.sse_heartbeat_seconds == 15.0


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
