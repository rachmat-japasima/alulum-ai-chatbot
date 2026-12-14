"""Deterministic ADK runtime used by the full-stack integration test.

Run this script from an Agent Runtime checkout with that checkout's current
directory on PYTHONPATH. It exercises the real FastAPI server, AgentEngine,
KnowledgeClient, and HTTP boundaries while replacing model reasoning with a
stable scripted runner.
"""

from __future__ import annotations

import asyncio
import os
from collections import Counter

import httpx
import uvicorn
from google.adk.events import Event
from google.genai import types
from runtime.config import Config
from runtime.engine import AgentEngine
from runtime.server import create_app
from tools.knowledge import KnowledgeClient


class DeterministicRunner:
    def __init__(self) -> None:
        self.counters = Counter()
        self.runs: list[dict[str, str]] = []
        self.http = httpx.AsyncClient()
        self.knowledge = KnowledgeClient(
            base_url=os.environ["AGENT_GO_API_BASE_URL"],
            token=os.environ["AGENT_GO_INTERNAL_TOKEN"],
            timeout_seconds=10,
            http_client=self.http,
        )

    async def run_async(self, **kwargs):
        state = kwargs.get("state_delta") or {}
        request_id = str(state.get("request_id") or "")
        message = ""
        new_message = kwargs.get("new_message")
        for part in getattr(new_message, "parts", None) or []:
            if getattr(part, "text", None):
                message += part.text

        lowered = message.lower()
        mode = "normal"
        if any(token in lowered for token in ("ppdb", "pendaftaran", "syarat")):
            mode = "knowledge"
        elif "partial" in lowered or "gagal" in lowered:
            mode = "failure"
        elif "slow" in lowered or "interrupt" in lowered:
            mode = "slow"
        elif "concurrent" in lowered:
            mode = "concurrent"

        self.counters["runs"] += 1
        self.counters[f"mode:{mode}"] += 1
        entry = {"request_id": request_id, "mode": mode, "status": "running"}
        self.runs.append(entry)

        try:
            if mode == "knowledge":
                yield Event(
                    author="customer_service_agent",
                    content=types.Content(
                        role="model",
                        parts=[
                            types.Part(
                                function_call=types.FunctionCall(
                                    name="search_knowledge",
                                    id=f"knowledge-{request_id}",
                                    args={"query": message[:500]},
                                )
                            )
                        ],
                    ),
                )
                self.counters["knowledge_requests"] += 1
                result = await self.knowledge.search(
                    query=message, request_id=request_id
                )
                self.counters["knowledge_calls"] += 1
                if result.get("status") != "ok":
                    raise RuntimeError("deterministic knowledge retrieval failed")
                yield Event(
                    author="customer_service_agent",
                    content=types.Content(
                        role="model",
                        parts=[
                            types.Part(
                                function_response=types.FunctionResponse(
                                    name="search_knowledge",
                                    id=f"knowledge-{request_id}",
                                    response=result,
                                )
                            )
                        ],
                    ),
                )
                if result.get("results"):
                    first = result["results"][0]
                    answer = f"Berdasarkan sumber resmi, {first['content']}"
                else:
                    self.counters["knowledge_empty"] += 1
                    answer = "Tidak ditemukan sumber resmi yang relevan."
            elif mode == "failure":
                yield Event(
                    author="customer_service_agent",
                    content=types.Content(
                        role="model",
                        parts=[types.Part(text="Jawaban sebagian tersimpan.")],
                    ),
                    partial=True,
                    turn_complete=False,
                )
                await asyncio.sleep(0.15)
                raise RuntimeError("deterministic provider failure")
            elif mode == "slow":
                yield Event(
                    author="customer_service_agent",
                    content=types.Content(
                        role="model",
                        parts=[types.Part(text="Jawaban sedang diproses.")],
                    ),
                    partial=True,
                    turn_complete=False,
                )
                await asyncio.sleep(20)
                answer = "Jawaban setelah jeda panjang."
            elif mode == "concurrent":
                await asyncio.sleep(2.5)
                answer = f"Jawaban concurrent untuk: {message}"
            else:
                await asyncio.sleep(0.2)
                answer = f"Jawaban deterministic untuk: {message}"

            yield Event(
                author="customer_service_agent",
                content=types.Content(
                    role="model",
                    parts=[types.Part(text=answer)],
                ),
                partial=True,
                turn_complete=True,
                usage_metadata=types.GenerateContentResponseUsageMetadata(
                    prompt_token_count=10,
                    candidates_token_count=max(1, len(answer.split())),
                    total_token_count=10 + max(1, len(answer.split())),
                ),
            )
            entry["status"] = "completed"
        except (asyncio.CancelledError, GeneratorExit):
            entry["status"] = "cancelled"
            raise
        except Exception:
            entry["status"] = "failed"
            raise


runner = DeterministicRunner()
config = Config(
    environment="e2e",
    internal_token=os.environ.get("AGENT_INTERNAL_TOKEN", ""),
    llm_api_key="deterministic-unused",
    llm_model="deterministic/test",
    go_api_base_url=os.environ["AGENT_GO_API_BASE_URL"],
    go_internal_token=os.environ["AGENT_GO_INTERNAL_TOKEN"],
    session_db_url="memory",
    run_timeout_seconds=30,
    log_level="INFO",
)
engine = AgentEngine(config, runner=runner)
app = create_app(config, engine)


@app.get("/test/stats")
async def stats():
    return {"counters": dict(runner.counters), "runs": runner.runs}


@app.post("/test/reset")
async def reset_stats():
    runner.counters.clear()
    runner.runs.clear()
    return {"status": "ok"}


if __name__ == "__main__":
    uvicorn.run(
        app,
        host=os.environ.get("E2E_ADK_HOST", "127.0.0.1"),
        port=int(os.environ.get("E2E_ADK_PORT", "18081")),
    )
