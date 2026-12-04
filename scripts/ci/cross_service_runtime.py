"""Deterministic provider adapter for the P8.3-F cross-service CI gate.

The execution path remains the candidate runtime's real FastAPI service,
supervisor, registry, AgentEngine, event translator, and HTTP control API.
"""

from __future__ import annotations

import asyncio
import os

import uvicorn
from google.adk.events import Event
from google.genai import types
from runtime.config import Config
from runtime.engine import AgentEngine
from runtime.server import create_app


class CrossServiceRunner:
    def __init__(self) -> None:
        self.slow_runs = 0

    @staticmethod
    def usage(
        prompt: int = 1, candidates: int = 1
    ) -> types.GenerateContentResponseUsageMetadata:
        return types.GenerateContentResponseUsageMetadata(
            prompt_token_count=prompt,
            candidates_token_count=candidates,
            total_token_count=prompt + candidates,
        )

    async def run_async(self, **kwargs):
        message = "".join(
            part.text or ""
            for part in getattr(kwargs.get("new_message"), "parts", None) or []
        )
        lowered = message.lower()

        if lowered.startswith("boundary-"):
            size = int(lowered.removeprefix("boundary-"))
            yield Event(
                author="customer_service_agent",
                content=types.Content(
                    role="model", parts=[types.Part(text="x" * size)]
                ),
                partial=True,
                turn_complete=True,
                usage_metadata=self.usage(candidates=size),
            )
            return

        if "recover completed integration answer" in lowered:
            yield Event(
                author="customer_service_agent",
                content=types.Content(
                    role="model", parts=[types.Part(text="deterministic partial")]
                ),
                partial=True,
                turn_complete=False,
            )
            yield Event(
                author="customer_service_agent",
                content=types.Content(role="model", parts=[types.Part(text="")]),
                turn_complete=True,
                usage_metadata=self.usage(),
            )
            return

        if "slow integration cancellation" in lowered:
            self.slow_runs += 1
            if self.slow_runs == 1:
                yield Event(
                    author="customer_service_agent",
                    content=types.Content(
                        role="model", parts=[types.Part(text="cancellable partial")]
                    ),
                    partial=True,
                    turn_complete=False,
                )
                abort_signal = kwargs.get("abort_signal")
                if abort_signal is not None:
                    await abort_signal.wait()
                else:
                    await asyncio.sleep(30)

        yield Event(
            author="customer_service_agent",
            content=types.Content(
                role="model", parts=[types.Part(text="deterministic complete")]
            ),
            partial=True,
            turn_complete=True,
            usage_metadata=self.usage(),
        )


runner = CrossServiceRunner()
config = Config(
    environment="e2e",
    internal_token=os.environ["AGENT_INTERNAL_TOKEN"],
    llm_api_key="deterministic-unused",
    llm_model="deterministic/test",
    go_api_base_url=os.environ.get("AGENT_GO_API_BASE_URL", "http://127.0.0.1:18080"),
    go_internal_token=os.environ["AGENT_GO_INTERNAL_TOKEN"],
    session_db_url="memory",
    run_timeout_seconds=30,
)
app = create_app(config, AgentEngine(config, runner=runner))


if __name__ == "__main__":
    uvicorn.run(
        app,
        host="127.0.0.1",
        port=int(os.environ.get("E2E_ADK_PORT", "18081")),
    )
