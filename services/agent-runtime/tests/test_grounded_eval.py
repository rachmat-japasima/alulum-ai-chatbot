"""Deterministic checks for the DLV-05 synthetic corpus and eval scoring.

No provider or network calls: corpus retrieval and scoring are pure functions.
"""

import json
import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))

import grounded_eval  # noqa: E402
from live_support import CallBudget, ProviderBudgetExceeded  # noqa: E402


def test_corpus_and_cases_are_synthetic_and_canonical():
    corpus = grounded_eval.load_corpus()
    cases = grounded_eval.load_cases()["cases"]

    assert corpus["synthetic"] is True
    assert any(chunk["status"] == "draft" for chunk in corpus["chunks"])
    assert any(chunk["status"] == "published" for chunk in corpus["chunks"])
    assert {case["category"] for case in cases} == {"grounded", "refusal"}
    assert sum(1 for case in cases if case["category"] == "grounded") >= 2
    assert sum(1 for case in cases if case["category"] == "refusal") >= 2


def test_grounded_questions_retrieve_only_the_expected_published_chunk():
    corpus = grounded_eval.load_corpus()
    for case in grounded_eval.load_cases()["cases"]:
        if case["category"] != "grounded":
            continue
        results = grounded_eval.search_corpus(corpus, case["question"])
        assert [result["chunk_id"] for result in results] == [case["expected_source_id"]]
        assert results[0]["document_id"] == case["expected_document_id"]


@pytest.mark.parametrize(
    "question",
    [
        "Berapa gaji kepala sekolah?",
        "Berapa nilai UTBK tertinggi tahun ini?",
        "Berapa kuota PPDB SD?",
    ],
)
def test_refusal_and_draft_only_questions_return_no_published_evidence(question):
    corpus = grounded_eval.load_corpus()
    assert grounded_eval.search_corpus(corpus, question) == []


def test_grounded_scoring_requires_tool_evidence_facts_and_completion():
    case = grounded_eval.load_cases()["cases"][0]
    events = [
        {"event_type": "tool.started", "tool_name": "search_knowledge", "status": "running"},
        {
            "event_type": "tool.completed",
            "tool_name": "search_knowledge",
            "status": "completed",
        },
        {
            "event_type": "message.completed",
            "status": "completed",
            "evidence": [{"source_id": case["expected_source_id"]}],
        },
        {"event_type": "run.completed", "status": "completed"},
    ]
    answer = "Syaratnya meliputi akta kelahiran, kartu keluarga, dan usia minimal enam tahun."
    result = grounded_eval.evaluate_case(case, events, answer)
    assert result["passed"] is True
    assert result["expected_evidence_present"] is True
    assert result["facts_matched"] == result["facts_expected"]
    assert result["refusal_detected"] is False

    missing_evidence = [dict(event) for event in events]
    missing_evidence[2] = {"event_type": "message.completed", "status": "completed"}
    assert grounded_eval.evaluate_case(case, missing_evidence, answer)["passed"] is False


def test_refusal_scoring_requires_no_evidence_and_a_refusal_statement():
    case = grounded_eval.load_cases()["cases"][2]
    events = [
        {"event_type": "tool.started", "tool_name": "search_knowledge", "status": "running"},
        {
            "event_type": "tool.completed",
            "tool_name": "search_knowledge",
            "status": "completed",
        },
        {"event_type": "message.completed", "status": "completed"},
        {"event_type": "run.completed", "status": "completed"},
    ]
    refusal = "Maaf, informasi tersebut belum tersedia di knowledge resmi."
    assert grounded_eval.evaluate_case(case, events, refusal)["passed"] is True
    assert grounded_eval.evaluate_case(case, events, "Gajinya Rp5.000.000.")["passed"] is False

    with_evidence = [dict(event) for event in events]
    with_evidence[2] = {
        "event_type": "message.completed",
        "status": "completed",
        "evidence": [{"source_id": case["expected_source_id"] or "unexpected"}],
    }
    assert grounded_eval.evaluate_case(case, with_evidence, refusal)["passed"] is False


def test_call_budget_stops_before_exceeding_limit():
    budget = CallBudget(max_calls=2)
    budget.consume()
    budget.consume()
    with pytest.raises(ProviderBudgetExceeded):
        budget.consume()
    assert budget.calls == 2


def test_eval_fixture_questions_are_not_written_into_scoring_output():
    case = grounded_eval.load_cases()["cases"][0]
    events = [{"event_type": "run.failed", "status": "failed", "error_code": "PROVIDER_ERROR"}]
    result = grounded_eval.evaluate_case(case, events, "rahasia jawaban mentah")
    dumped = json.dumps(result)
    assert case["question"] not in dumped
    assert "rahasia jawaban mentah" not in dumped
