"""Canonical v1.1 malformed-input parity for RunRequest.

Every case is checked against the runtime model. When the committed canonical
schemas are available through AGENT_CONTRACTS_DIR (or the repo's
packages/contracts), the same payload is also checked against JSON Schema.
"""

import json
import os
from pathlib import Path

import pytest
from pydantic import ValidationError

from runtime.server import RunRequest

CONVERSATION_ID = "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69"
REQUEST_ID = "11111111-1111-4111-8111-111111111111"
UNIT_A = "9b1d2c3e-4f5a-6b7c-8d9e-0f1a2b3c4d5e"
UNIT_B = "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"


def payload(**overrides):
    body = {
        "contract_version": "1.1",
        "request_id": REQUEST_ID,
        "trace_id": "trace-1",
        "conversation_id": CONVERSATION_ID,
        "channel": "web",
        "user_message": "Halo",
        "locale": "id-ID",
        "context": {},
        "validated_scope": {"type": "all_units"},
        "allowed_tools": ["search_knowledge"],
        "response_mode": "stream",
        "timeout_ms": 60000,
    }
    body.update(overrides)
    return body


def runtime_accepts(instance):
    try:
        RunRequest.model_validate(instance)
    except ValidationError:
        return False
    return True


def canonical_contracts_dir() -> Path:
    configured = os.environ.get("AGENT_CONTRACTS_DIR")
    if configured:
        return Path(configured)
    return Path(__file__).resolve().parents[3] / "packages" / "contracts"


def canonical_request_schema():
    path = canonical_contracts_dir() / "events" / "agent-runtime.request.v1.schema.json"
    if not path.exists():
        required = os.environ.get("AGENT_REQUIRE_CONTRACT_SCHEMAS", "").lower() in {
            "1",
            "true",
            "yes",
            "on",
        }
        if required:
            pytest.fail(f"required request schema is missing: {path}")
        return None
    return json.loads(path.read_text())


def schema_accepts(instance, schema):
    import jsonschema

    try:
        jsonschema.validate(instance, schema)
    except jsonschema.exceptions.ValidationError:
        return False
    return True


VALID_SCOPES = [
    pytest.param({"type": "system"}, id="system-without-ids"),
    pytest.param({"type": "system", "education_unit_ids": []}, id="system-empty-ids"),
    pytest.param({"type": "all_units"}, id="all-units-without-ids"),
    pytest.param({"type": "all_units", "education_unit_ids": []}, id="all-units-empty-ids"),
    pytest.param({"type": "unit", "education_unit_ids": [UNIT_A]}, id="unit-one-id"),
    pytest.param(
        {"type": "selected_units", "education_unit_ids": [UNIT_A, UNIT_B]},
        id="selected-units-many-ids",
    ),
]


@pytest.mark.parametrize("scope", VALID_SCOPES)
def test_valid_canonical_scopes_are_accepted(scope):
    instance = payload(validated_scope=scope)

    assert runtime_accepts(instance) is True
    schema = canonical_request_schema()
    if schema is not None:
        assert schema_accepts(instance, schema) is True


INVALID_CASES = [
    pytest.param(
        {"validated_scope": {"type": "unit"}},
        id="unit-without-ids",
    ),
    pytest.param(
        {"validated_scope": {"type": "unit", "education_unit_ids": []}},
        id="unit-empty-ids",
    ),
    pytest.param(
        {
            "validated_scope": {
                "type": "unit",
                "education_unit_ids": [UNIT_A, UNIT_B],
            }
        },
        id="unit-multiple-ids",
    ),
    pytest.param(
        {"validated_scope": {"type": "system", "education_unit_ids": [UNIT_A]}},
        id="system-with-ids",
    ),
    pytest.param(
        {"validated_scope": {"type": "all_units", "education_unit_ids": [UNIT_A]}},
        id="all-units-with-ids",
    ),
    pytest.param(
        {"validated_scope": {"type": "selected_units"}},
        id="selected-units-without-ids",
    ),
    pytest.param(
        {"validated_scope": {"type": "selected_units", "education_unit_ids": []}},
        id="selected-units-empty-ids",
    ),
    pytest.param({"request_id": f" {REQUEST_ID}"}, id="request-id-leading-space"),
    pytest.param({"request_id": f"{REQUEST_ID} "}, id="request-id-trailing-space"),
    pytest.param({"request_id": " "}, id="request-id-only-space"),
    pytest.param(
        {"request_id": f"{REQUEST_ID[:8]}\n{REQUEST_ID[8:]}"}, id="request-id-internal-line-break"
    ),
    pytest.param({"trace_id": " trace-1"}, id="trace-id-leading-space"),
    pytest.param({"trace_id": "trace-1 "}, id="trace-id-trailing-space"),
    pytest.param({"user_message": "é" * 20001}, id="message-over-character-limit"),
]


@pytest.mark.parametrize("overrides", INVALID_CASES)
def test_malformed_requests_are_rejected_by_runtime_and_schema(overrides):
    instance = payload(**overrides)

    assert runtime_accepts(instance) is False
    schema = canonical_request_schema()
    if schema is not None:
        assert schema_accepts(instance, schema) is False


def test_non_canonical_uuid_text_is_rejected():
    instance = payload(conversation_id=CONVERSATION_ID.replace("-", ""))

    assert runtime_accepts(instance) is False


def test_non_ascii_message_at_character_limit_is_accepted():
    instance = payload(user_message="é" * 20000)

    assert runtime_accepts(instance) is True
    schema = canonical_request_schema()
    if schema is not None:
        assert schema_accepts(instance, schema) is True


def test_context_over_32_kib_is_a_runtime_only_constraint():
    instance = payload(context={"blob": "x" * 40000})

    assert runtime_accepts(instance) is False
    schema = canonical_request_schema()
    if schema is not None:
        # JSON Schema has no serialized-byte limit; this is an added runtime guard.
        assert schema_accepts(instance, schema) is True
