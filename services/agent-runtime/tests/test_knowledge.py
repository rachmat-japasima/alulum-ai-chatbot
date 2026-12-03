import json
from types import SimpleNamespace

import httpx

from tools.knowledge import KnowledgeClient, build_tools


def make_client(handler):
    http = httpx.AsyncClient(transport=httpx.MockTransport(handler))
    client = KnowledgeClient(
        base_url="http://api:8080/",
        token="go-token",
        timeout_seconds=2,
        http_client=http,
    )
    return client, http


async def test_search_forwards_scope_and_normalizes_results():
    seen = {}

    def handler(request: httpx.Request) -> httpx.Response:
        seen["path"] = request.url.path
        seen["token"] = request.headers.get("x-internal-token")
        seen["body"] = json.loads(request.content)
        return httpx.Response(
            200,
            json={
                "results": [
                    {
                        "chunk_id": "chunk-1",
                        "document_id": "doc-1",
                        "title": "PPDB",
                        "content": "x" * 5000,
                        "score": 0.9,
                        "education_unit_id": "sd",
                        "private": "drop me",
                    },
                    {"content": "   "},
                    "junk",
                ]
            },
        )

    client, http = make_client(handler)
    try:
        result = await client.search(
            query="syarat ppdb",
            scope={"unit_ids": ["sd"]},
            conversation_id="conv-1",
            request_id="req-1",
        )
    finally:
        await http.aclose()

    assert seen == {
        "path": "/internal/v1/knowledge/search",
        "token": "go-token",
        "body": {
            "request_id": "req-1",
            "conversation_id": "conv-1",
            "query": "syarat ppdb",
            "scope": {"unit_ids": ["sd"]},
            "limit": 5,
        },
    }
    assert result["status"] == "ok"
    assert result["untrusted_content"] is True
    assert result["insufficient_evidence"] is False
    assert len(result["results"]) == 1
    assert len(result["results"][0]["content"]) == 1200
    assert result["results"][0]["chunk_id"] == "chunk-1"
    assert "private" not in result["results"][0]


async def test_upstream_failure_is_sanitized():
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(500, text="upstream secret detail")

    client, http = make_client(handler)
    try:
        result = await client.search(query="q", scope={}, conversation_id="c", request_id="r")
    finally:
        await http.aclose()

    assert result == {"status": "error", "error_code": "KNOWLEDGE_UNAVAILABLE"}
    assert "secret" not in json.dumps(result)


async def test_invalid_upstream_payload_is_rejected():
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json={"unexpected": []})

    client, http = make_client(handler)
    try:
        result = await client.search(query="q", scope={}, conversation_id="c", request_id="r")
    finally:
        await http.aclose()

    assert result == {"status": "error", "error_code": "KNOWLEDGE_INVALID_RESPONSE"}


async def test_tool_requires_allowlist_and_skips_upstream_call():
    calls = 0

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal calls
        calls += 1
        return httpx.Response(200, json={"results": []})

    client, http = make_client(handler)
    tools = build_tools(client)
    try:
        result = await tools[0]("syarat ppdb", SimpleNamespace(state={"allowed_tools": []}))
    finally:
        await http.aclose()

    assert result == {"status": "error", "error_code": "TOOL_NOT_ALLOWED"}
    assert calls == 0


async def test_tool_forwards_state_values():
    seen = {}

    def handler(request: httpx.Request) -> httpx.Response:
        seen["body"] = json.loads(request.content)
        return httpx.Response(200, json={"results": [{"content": "ok"}]})

    client, http = make_client(handler)
    tools = build_tools(client)
    try:
        result = await tools[0](
            "  syarat ppdb  ",
            SimpleNamespace(
                state={
                    "allowed_tools": ["search_knowledge"],
                    "validated_scope": {"unit_ids": ["smp"]},
                    "conversation_id": "conv-9",
                    "request_id": "req-9",
                }
            ),
        )
    finally:
        await http.aclose()

    assert result["status"] == "ok"
    assert seen["body"]["query"] == "syarat ppdb"
    assert seen["body"]["scope"] == {"unit_ids": ["smp"]}
    assert seen["body"]["conversation_id"] == "conv-9"
    assert seen["body"]["request_id"] == "req-9"


async def test_tool_rejects_blank_query():
    def handler(request: httpx.Request) -> httpx.Response:
        raise AssertionError("upstream must not be called")

    client, http = make_client(handler)
    tools = build_tools(client)
    try:
        result = await tools[0](
            "   ",
            SimpleNamespace(state={"allowed_tools": ["search_knowledge"]}),
        )
    finally:
        await http.aclose()

    assert result == {"status": "error", "error_code": "INVALID_QUERY"}
