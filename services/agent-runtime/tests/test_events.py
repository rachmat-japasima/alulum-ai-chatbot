from google.adk.events import Event
from google.genai import types

from runtime.events import EventTranslator


def make_event(parts, *, partial=False, turn_complete=False, **kwargs):
    return Event(
        author="customer_service_agent",
        content=types.Content(role="model", parts=parts),
        partial=partial,
        turn_complete=turn_complete,
        **kwargs,
    )


def test_text_is_streamed_once_per_turn_and_thoughts_are_hidden():
    translator = EventTranslator("run-1", provider="deepseek", model="deepseek/deepseek-chat")

    events = translator.feed(make_event([types.Part(text="Halo")], partial=True))
    assert [event["event_type"] for event in events] == ["message.delta"]
    assert events[0]["contract_version"] == "1.1"
    assert events[0]["status"] == "streaming"
    assert events[0]["content_delta"] == "Halo"
    assert "schema_version" not in events[0]
    assert "request_id" not in events[0]
    assert "conversation_id" not in events[0]

    duplicate = translator.feed(make_event([types.Part(text="Halo")], turn_complete=True))
    assert duplicate == []

    thought = translator.feed(make_event([types.Part(text="internal", thought=True)]))
    assert thought == []

    completed = translator.message_completed()
    assert completed["event_type"] == "message.completed"
    assert completed["status"] == "completed"
    assert "content" not in completed
    assert "evidence" not in completed


def test_next_turn_text_is_not_dropped_after_turn_complete():
    translator = EventTranslator("run-1")

    translator.feed(
        make_event([types.Part(text="Saya cek dulu. ")], partial=True, turn_complete=True)
    )
    events = translator.feed(make_event([types.Part(text="Berikut informasinya.")], partial=False))

    assert [event["content_delta"] for event in events] == ["Berikut informasinya."]


def test_function_call_and_response_become_tool_events():
    translator = EventTranslator("run-1")

    call = translator.feed(
        make_event(
            [types.Part(function_call=types.FunctionCall(name="search_knowledge", id="call-1"))]
        )
    )
    assert call[0]["event_type"] == "tool.started"
    assert call[0]["tool_name"] == "search_knowledge"
    assert call[0]["status"] == "running"
    assert "tool_call_id" not in call[0]

    response = translator.feed(
        make_event(
            [
                types.Part(
                    function_response=types.FunctionResponse(
                        name="search_knowledge",
                        id="call-1",
                        response={"status": "error", "error_code": "KNOWLEDGE_UNAVAILABLE"},
                    )
                )
            ]
        )
    )
    assert response[0]["event_type"] == "tool.completed"
    assert response[0]["status"] == "failed"
    assert "response" not in response[0]


def test_provider_error_becomes_sanitized_run_failed():
    translator = EventTranslator("run-1")

    events = translator.feed(
        Event(
            author="customer_service_agent",
            error_code="PROVIDER",
            error_message="secret detail",
        )
    )

    assert translator.failed is True
    assert events[0]["event_type"] == "run.failed"
    assert events[0]["status"] == "failed"
    assert events[0]["error_code"] == "PROVIDER_ERROR"
    assert "message" not in events[0]


def test_usage_is_captured_in_canonical_shape():
    translator = EventTranslator("run-1", provider="deepseek", model="deepseek/deepseek-chat")

    translator.feed(
        Event(
            author="customer_service_agent",
            usage_metadata=types.GenerateContentResponseUsageMetadata(
                prompt_token_count=10,
                candidates_token_count=4,
                total_token_count=14,
            ),
        )
    )

    completed = translator.run_completed()
    assert completed["event_type"] == "run.completed"
    assert completed["status"] == "completed"
    assert completed["usage"] == {
        "provider": "deepseek",
        "model": "deepseek/deepseek-chat",
        "input_tokens": 10,
        "output_tokens": 4,
    }
    assert "total_tokens" not in completed["usage"]


def test_cancelled_event_uses_canonical_terminal_shape():
    translator = EventTranslator("run-1")

    event = translator.run_cancelled("CANCELLED")

    assert event["event_type"] == "run.cancelled"
    assert event["status"] == "cancelled"
    assert event["error_code"] == "CANCELLED"


def test_evidence_is_identifiers_only_and_never_raw_content():
    translator = EventTranslator("run-1")

    translator.feed(
        make_event(
            [
                types.Part(
                    function_response=types.FunctionResponse(
                        name="search_knowledge",
                        id="call-1",
                        response={
                            "status": "ok",
                            "results": [
                                {
                                    "chunk_id": "chunk-1",
                                    "document_id": "doc-1",
                                    "title": "Syarat PPDB",
                                    "content": "secret raw document text",
                                },
                                {"source_id": "source-2"},
                            ],
                        },
                    )
                )
            ]
        )
    )

    completed = translator.message_completed()
    assert completed["evidence"] == [
        {
            "source_id": "chunk-1",
            "document_title": "Syarat PPDB",
            "reference": "doc-1",
        },
        {"source_id": "source-2"},
    ]
    assert "secret raw document text" not in str(completed)
