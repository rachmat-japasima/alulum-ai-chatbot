#!/usr/bin/env python3
"""Fail unless required Python contract tests ran, passed, and did not skip."""

from __future__ import annotations

import sys
import xml.etree.ElementTree as ET

REQUIRED = {
    "test_control_snapshots_match_go_schema_when_available",
    "test_events_and_request_match_canonical_schemas",
    "test_malformed_control_request_id_returns_400",
    "test_non_canonical_uuid_text_is_rejected",
    "test_terminal_content_boundaries_are_explicit",
    "test_cancel_before_admission_creates_tombstone_and_blocks_late_admit",
}


def main() -> None:
    if len(sys.argv) != 2:
        raise SystemExit("usage: assert-python-contract-junit.py <junit.xml>")
    root = ET.parse(sys.argv[1]).getroot()
    cases = list(root.iter("testcase"))
    names = {case.attrib.get("name", "").split("[", 1)[0] for case in cases}
    skipped = sum(1 for case in cases if case.find("skipped") is not None)
    failed = sum(
        1
        for case in cases
        if case.find("failure") is not None or case.find("error") is not None
    )
    missing = sorted(REQUIRED - names)
    if not cases or skipped or failed or missing:
        raise SystemExit(
            f"python tests={len(cases)} failed={failed} skipped={skipped} "
            f"missing_required={missing}"
        )
    print(f"python_tests={len(cases)} passed={len(cases)} failed=0 skipped=0")


if __name__ == "__main__":
    main()
