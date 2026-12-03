from __future__ import annotations

import asyncio
import json
import time
import uuid
from collections import Counter
from typing import Any

from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse, StreamingResponse
import uvicorn

app = FastAPI()
counters: Counter[str] = Counter()
runs: list[dict[str, Any]] = []


def user_text(messages: list[dict[str, Any]]) -> str:
    for message in reversed(messages):
        if message.get("role") == "user":
            content = message.get("content")
            if isinstance(content, str):
                return content
            if isinstance(content, list):
                return "".join(str(part.get("text", "")) for part in content if isinstance(part, dict))
    return ""


def mode_for(text: str) -> str:
    lowered = text.lower()
    if any(token in lowered for token in ("ppdb", "pendaftaran", "syarat")):
        return "knowledge"
    if "partial fail" in lowered or "gagal sebagian" in lowered:
        return "failure"
    if "slow" in lowered or "cancel" in lowered or "interrupt" in lowered:
        return "slow"
    if "concurrent" in lowered:
        return "concurrent"
    return "normal"


def chunk(payload: dict[str, Any]) -> str:
    return "data: " + json.dumps(payload, separators=(",", ":")) + "\n\n"


def base_chunk(delta: dict[str, Any], finish: str | None = None) -> dict[str, Any]:
    return {
        "id": "chatcmpl-alulum-test",
        "object": "chat.completion.chunk",
        "created": int(time.time()),
        "model": "alulum-test",
        "choices": [{"index": 0, "delta": delta, "finish_reason": finish}],
    }


@app.get("/test/stats")
async def stats() -> dict[str, Any]:
    return {"counters": dict(counters), "runs": runs}


@app.post("/test/reset")
async def reset() -> dict[str, str]:
    counters.clear()
    runs.clear()
    return {"status": "ok"}


@app.post("/v1/chat/completions")
async def completions(request: Request):
    body = await request.json()
    messages = body.get("messages") or []
    text = user_text(messages)
    mode = mode_for(text)
    has_tool_result = any(message.get("role") == "tool" for message in messages)
    stream = bool(body.get("stream"))
    counters["requests"] += 1
    counters[f"mode:{mode}"] += 1
    entry = {"mode": mode, "stream": stream, "has_tool_result": has_tool_result, "text": text[:160]}
    runs.append(entry)

    if mode == "knowledge" and not has_tool_result:
        lowered = text.lower()
        if "cross unit" in lowered:
            query_text = "PPDB cross unit"
        elif "ppdb" in lowered:
            query_text = "syarat PPDB SD"
        else:
            query_text = text[:500]
        query = json.dumps({"query": query_text}, ensure_ascii=False)
        if not stream:
            return JSONResponse({
                "id": "chatcmpl-alulum-test",
                "object": "chat.completion",
                "created": int(time.time()),
                "model": "alulum-test",
                "choices": [{
                    "index": 0,
                    "message": {
                        "role": "assistant",
                        "content": None,
                        "tool_calls": [{
                            "id": "call-knowledge-test",
                            "type": "function",
                            "function": {"name": "search_knowledge", "arguments": query},
                        }],
                    },
                    "finish_reason": "tool_calls",
                }],
                "usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
            })

        async def tool_stream():
            yield chunk(base_chunk({"role": "assistant", "tool_calls": [{
                "index": 0,
                "id": "call-knowledge-test",
                "type": "function",
                "function": {"name": "search_knowledge", "arguments": query},
            }]}))
            yield chunk(base_chunk({}, "tool_calls"))
            yield "data: [DONE]\n\n"
        return StreamingResponse(tool_stream(), media_type="text/event-stream")

    if mode == "knowledge":
        answer = "Berdasarkan sumber resmi, Syarat PPDB SD adalah akta kelahiran dan kartu keluarga. Dokumen harus dipublikasikan dan masih berlaku."
    elif mode == "concurrent":
        answer = "Jawaban concurrent deterministic."
    elif mode == "slow":
        answer = "Jawaban setelah jeda panjang."
    elif mode == "failure":
        answer = "Jawaban sebagian tersimpan."
    else:
        answer = "Jawaban deterministic untuk: " + text

    if not stream:
        if mode == "failure":
            return JSONResponse({"error": {"message": "deterministic provider failure", "type": "server_error"}}, status_code=500)
        if mode == "slow":
            await asyncio.sleep(30.0)
        elif mode == "concurrent":
            await asyncio.sleep(2.0)
        return JSONResponse({
            "id": "chatcmpl-alulum-test",
            "object": "chat.completion",
            "created": int(time.time()),
            "model": "alulum-test",
            "choices": [{"index": 0, "message": {"role": "assistant", "content": answer}, "finish_reason": "stop"}],
            "usage": {"prompt_tokens": 10, "completion_tokens": max(1, len(answer.split())), "total_tokens": 10 + max(1, len(answer.split()))},
        })

    async def answer_stream():
        yield chunk(base_chunk({"role": "assistant", "content": answer[:24]}))
        if mode == "failure":
            await asyncio.sleep(0.2)
            raise RuntimeError("deterministic provider stream failure")
        if mode == "slow":
            await asyncio.sleep(30.0)
        elif mode == "concurrent":
            await asyncio.sleep(2.0)
        if len(answer) > 24:
            yield chunk(base_chunk({"content": answer[24:]}))
        yield chunk(base_chunk({}, "stop"))
        yield "data: [DONE]\n\n"

    return StreamingResponse(answer_stream(), media_type="text/event-stream")


if __name__ == "__main__":
    uvicorn.run(app, host="127.0.0.1", port=18082, log_level="info")
