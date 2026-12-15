"""Shared bounded-live-call helpers for opt-in provider spike scripts.

These helpers instrument the real ADK Runner + LiteLlm path so every model
request is counted and retries are bounded by the caller's Config. They never
log prompts, responses, credentials, or raw provider payloads.
"""

from __future__ import annotations

import os
from collections.abc import Callable, Iterator
from contextlib import contextmanager, redirect_stderr, redirect_stdout
from dataclasses import dataclass
from types import SimpleNamespace
from typing import Any

import httpx
from google.adk.models.lite_llm import LiteLlm
from google.adk.runners import Runner
from google.adk.sessions import InMemorySessionService
from pydantic import PrivateAttr

from agents.customer_service import build_customer_service_agent
from runtime.config import Config
from runtime.engine import AgentEngine
from tools.knowledge import KnowledgeClient, build_tools

APP_NAME = "alulum-agent-runtime"


@contextmanager
def suppress_library_output() -> Iterator[None]:
    """Keep provider/ADK diagnostics off stdout and stderr."""
    with open(os.devnull, "w") as sink, redirect_stdout(sink), redirect_stderr(sink):
        yield


class ProviderBudgetExceeded(RuntimeError):
    """Raised before a provider request that would exceed the call budget."""


@dataclass
class CallBudget:
    max_calls: int
    calls: int = 0
    input_tokens: int = 0
    output_tokens: int = 0
    calls_with_usage: int = 0

    def consume(self) -> None:
        if self.calls >= self.max_calls:
            raise ProviderBudgetExceeded(f"provider call budget exhausted ({self.max_calls})")
        self.calls += 1

    def record_usage(self, usage: Any) -> None:
        input_tokens = getattr(usage, "prompt_token_count", None)
        output_tokens = getattr(usage, "candidates_token_count", None)
        if isinstance(input_tokens, int) and isinstance(output_tokens, int):
            self.input_tokens += input_tokens
            self.output_tokens += output_tokens
            self.calls_with_usage += 1

    def snapshot(self) -> dict[str, int]:
        return {
            "calls": self.calls,
            "input_tokens": self.input_tokens,
            "output_tokens": self.output_tokens,
        }


class CountingLiteLlm(LiteLlm):
    """LiteLlm wrapper that counts model calls and observed token usage."""

    _budget: Any = PrivateAttr()

    def __init__(self, *, model: str, budget: CallBudget, **kwargs: Any) -> None:
        super().__init__(model=model, **kwargs)
        self._budget = budget

    async def generate_content_async(self, llm_request: Any, stream: bool = False):
        self._budget.consume()
        async for response in super().generate_content_async(llm_request, stream=stream):
            usage = getattr(response, "usage_metadata", None)
            if usage is not None:
                self._budget.record_usage(usage)
            yield response


def build_engine(
    config: Config,
    budget: CallBudget,
    *,
    agent_builder: Callable[..., Any] | None = None,
) -> tuple[AgentEngine, httpx.AsyncClient]:
    """Build the production ADK engine path with a counted, bounded model."""
    kwargs: dict[str, Any] = {
        "api_key": config.llm_api_key,
        "timeout": config.llm_timeout_seconds,
        "num_retries": config.llm_max_retries,
    }
    if config.llm_api_base:
        kwargs["api_base"] = config.llm_api_base
    model = CountingLiteLlm(model=config.llm_model, budget=budget, **kwargs)
    http = httpx.AsyncClient()
    knowledge = KnowledgeClient(
        base_url=config.go_api_base_url,
        token=config.go_internal_token,
        timeout_seconds=config.tool_timeout_seconds,
        http_client=http,
    )
    builder = agent_builder or build_customer_service_agent
    agent = builder(model=model, tools=build_tools(knowledge))
    runner = Runner(
        app_name=APP_NAME,
        agent=agent,
        session_service=InMemorySessionService(),
        auto_create_session=True,
    )
    return AgentEngine(config, runner=runner), http


def make_request(
    *,
    request_id: str,
    conversation_id: str,
    user_message: str,
    timeout_ms: int = 60000,
    trace_id: str = "live-spike-trace",
) -> SimpleNamespace:
    return SimpleNamespace(
        contract_version="1.1",
        request_id=request_id,
        trace_id=trace_id,
        conversation_id=conversation_id,
        channel="web",
        user_message=user_message,
        locale="id-ID",
        context={},
        validated_scope={"type": "all_units", "education_unit_ids": []},
        allowed_tools=["search_knowledge"],
        response_mode="stream",
        timeout_ms=timeout_ms,
    )


def estimate_cost_usd(model: str, input_tokens: int, output_tokens: int) -> float | None:
    """Estimate cost from LiteLLM's bundled model table (no network call)."""
    try:
        import litellm

        costs = litellm.model_cost
        info = costs.get(model) or costs.get(model.split("/", 1)[-1]) or {}
        input_rate = info.get("input_cost_per_token")
        output_rate = info.get("output_cost_per_token")
        if input_rate is None or output_rate is None:
            return None
        return round(
            input_tokens * float(input_rate) + output_tokens * float(output_rate),
            8,
        )
    except Exception:  # noqa: BLE001 - optional reporting only
        return None
