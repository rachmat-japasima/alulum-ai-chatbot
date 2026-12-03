"""ADK session backend selection.

`memory` is for local tests only. The default SQLite file keeps execution
state across process restarts on a single replica. For multi-replica or
PostgreSQL deployments set AGENT_SESSION_DB_URL to a supported SQLAlchemy
URL and add the matching async driver.
"""

from __future__ import annotations

from google.adk.sessions import DatabaseSessionService, InMemorySessionService
from google.adk.sessions.base_session_service import BaseSessionService

from runtime.config import Config

MEMORY_URLS = {"", "memory", "inmemory", "in-memory"}


def build_session_service(config: Config) -> BaseSessionService:
    url = config.session_db_url.strip()
    if url.lower() in MEMORY_URLS:
        return InMemorySessionService()
    return DatabaseSessionService(db_url=url)
