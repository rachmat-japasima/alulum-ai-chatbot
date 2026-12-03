import pytest

from runtime.config import Config


@pytest.fixture
def config() -> Config:
    return Config(
        environment="test",
        internal_token="test-internal-token",
        llm_api_key="test-llm-key",
        go_internal_token="test-go-token",
        session_db_url="memory",
        run_registry_path=":memory:",
        log_level="WARNING",
    )
