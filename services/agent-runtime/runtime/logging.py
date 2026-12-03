"""Minimal structured JSON logging. Never log message content or secrets."""

from __future__ import annotations

import json
import logging
from datetime import UTC, datetime

SERVICE = "agent-runtime"
_configured = False


class JsonFormatter(logging.Formatter):
    def __init__(self, environment: str) -> None:
        super().__init__()
        self.environment = environment

    def format(self, record: logging.LogRecord) -> str:
        payload = {
            "timestamp": datetime.now(UTC).isoformat(),
            "level": record.levelname,
            "service": SERVICE,
            "environment": self.environment,
            "event": record.getMessage(),
        }
        payload.update(getattr(record, "fields", {}))
        if record.exc_info and record.exc_info[0] is not None:
            payload["exception"] = record.exc_info[0].__name__
        return json.dumps(payload, ensure_ascii=False, separators=(",", ":"))


def configure(level: str, environment: str) -> None:
    global _configured
    if _configured:
        return
    handler = logging.StreamHandler()
    handler.setFormatter(JsonFormatter(environment))
    root = logging.getLogger()
    root.handlers[:] = [handler]
    root.setLevel(getattr(logging, level, logging.INFO))
    _configured = True


def log(event: str, level: int = logging.INFO, **fields) -> None:
    logging.getLogger(SERVICE).log(level, event, extra={"fields": fields})
