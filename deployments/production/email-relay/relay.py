#!/usr/bin/env python3
"""Production HTTPS-to-Gmail-API webhook relay for auth/security email.

Implements the web app AUTH_EMAIL_WEBHOOK_URL contract:
POST /send with JSON {from,to,subject,text,category} and
Authorization: Bearer <AUTH_EMAIL_WEBHOOK_SECRET>.

The public endpoint is terminated by Caddy and routed only to /send. The relay
uses OAuth 2.0 refresh tokens and Gmail API HTTPS send on port 443, validates
the configured sender, accepts arbitrary valid recipient addresses (auth email
is not limited to a fixed allowlist), and never logs or returns credentials,
tokens, addresses, subjects, categories, or bodies.
"""

from __future__ import annotations

import base64
import hmac
import json
import os
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from email.message import EmailMessage
from email.policy import SMTP as SMTP_POLICY
from email.utils import formatdate, make_msgid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Mapping

GMAIL_TOKEN_URL = "https://oauth2.googleapis.com/token"
GMAIL_SEND_URL = "https://gmail.googleapis.com/gmail/v1/users/me/messages/send"
GMAIL_CLIENT_ID_SUFFIX = ".apps.googleusercontent.com"
GMAIL_API_TIMEOUT_SECONDS = 15
GMAIL_TOKEN_ATTEMPTS = 2
GMAIL_TOKEN_RETRY_DELAY_SECONDS = 0.2
MAX_API_RESPONSE_BYTES = 64 * 1024
MAX_OAUTH_TOKEN_CHARS = 4096
MAX_BODY_BYTES = 1024 * 1024
MAX_SUBJECT_CHARS = 200
MAX_TEXT_CHARS = 500_000
MAX_CATEGORY_CHARS = 64
MAX_EMAIL_CHARS = 254
DEFAULT_LISTEN_PORT = 8081
DEFAULT_RATE_PER_MINUTE = 30.0
DEFAULT_RATE_BURST = 10.0
DEFAULT_MAX_CONCURRENT_SENDERS = 2
DEFAULT_MAX_CONNECTIONS = 64
DEFAULT_CONNECTION_TIMEOUT_SECONDS = 10.0

@dataclass(frozen=True)
class RelayConfig:
    secret: str
    from_addr: str
    gmail_account: str
    gmail_client_id: str
    gmail_client_secret: str
    gmail_refresh_token: str
    listen_port: int
    rate_per_minute: float
    rate_burst: float
    max_concurrent_senders: int
    max_connections: int
    connection_timeout: float
    token_url: str = GMAIL_TOKEN_URL
    send_url: str = GMAIL_SEND_URL
    api_timeout: float = GMAIL_API_TIMEOUT_SECONDS
    token_retry_delay: float = GMAIL_TOKEN_RETRY_DELAY_SECONDS


def _valid_email(value: str, *, max_len: int = MAX_EMAIL_CHARS) -> bool:
    if not value or len(value) > max_len or value != value.strip():
        return False
    if not value.isascii():
        return False
    if any(ch in value for ch in "\r\n\t ,;<>"):
        return False
    if value.count("@") != 1:
        return False
    local, domain = value.rsplit("@", 1)
    if not local or not domain or local.startswith(".") or local.endswith("."):
        return False
    if ".." in local or ".." in domain:
        return False
    if not all(ch.isalnum() or ch in ".!#$%&'*+/=?^_`{|}~-" for ch in local):
        return False
    labels = domain.split(".")
    if len(labels) < 2:
        return False
    for label in labels:
        if not label or len(label) > 63:
            return False
        if not (label[0].isalnum() and label[-1].isalnum()):
            return False
        if not all(ch.isalnum() or ch == "-" for ch in label):
            return False
    return True


def _positive_float(value: str, name: str, default: float) -> float:
    if value == "":
        return default
    try:
        parsed = float(value)
    except ValueError as exc:
        raise ValueError(f"{name} must be a number") from exc
    if parsed <= 0 or parsed != parsed or parsed in (float("inf"), float("-inf")):
        raise ValueError(f"{name} must be a positive finite number")
    return parsed


def _positive_int(value: str, name: str, default: int) -> int:
    if value == "":
        return default
    try:
        parsed = int(value)
    except ValueError as exc:
        raise ValueError(f"{name} must be an integer") from exc
    if parsed <= 0:
        raise ValueError(f"{name} must be positive")
    return parsed


def _valid_single_line_token(value: str, *, max_len: int = MAX_OAUTH_TOKEN_CHARS) -> bool:
    if not value or len(value) > max_len or value.startswith("__OWNER_"):
        return False
    return all(33 <= ord(ch) <= 126 for ch in value)

def load_config(environment: Mapping[str, str]) -> RelayConfig:
    secret = environment.get("AUTH_EMAIL_WEBHOOK_SECRET", "")
    if len(secret) < 32 or any(ch in secret for ch in "\r\n\t "):
        raise ValueError("AUTH_EMAIL_WEBHOOK_SECRET must be a 32+ character single token")
    from_addr = environment.get("AUTH_EMAIL_FROM", "")
    if not _valid_email(from_addr):
        raise ValueError("AUTH_EMAIL_FROM must be a valid bare email address")
    gmail_account = environment.get("GMAIL_API_ACCOUNT", "")
    if not _valid_email(gmail_account) or gmail_account.casefold() != from_addr.casefold():
        raise ValueError("GMAIL_API_ACCOUNT must be a valid bare email equal to AUTH_EMAIL_FROM")
    gmail_client_id = environment.get("GMAIL_API_CLIENT_ID", "")
    if (
        not _valid_single_line_token(gmail_client_id, max_len=254)
        or not gmail_client_id.endswith(GMAIL_CLIENT_ID_SUFFIX)
    ):
        raise ValueError("GMAIL_API_CLIENT_ID must be a single-line Google OAuth client ID")
    gmail_client_secret = environment.get("GMAIL_API_CLIENT_SECRET", "")
    if not _valid_single_line_token(gmail_client_secret):
        raise ValueError("GMAIL_API_CLIENT_SECRET is required")
    gmail_refresh_token = environment.get("GMAIL_API_REFRESH_TOKEN", "")
    if not _valid_single_line_token(gmail_refresh_token):
        raise ValueError("GMAIL_API_REFRESH_TOKEN is required")
    listen_port = _positive_int(
        environment.get("EMAIL_RELAY_PORT", ""), "EMAIL_RELAY_PORT", DEFAULT_LISTEN_PORT
    )
    if listen_port > 65535:
        raise ValueError("EMAIL_RELAY_PORT must be between 1 and 65535")
    rate_per_minute = _positive_float(
        environment.get("EMAIL_RELAY_RATE_PER_MINUTE", ""),
        "EMAIL_RELAY_RATE_PER_MINUTE",
        DEFAULT_RATE_PER_MINUTE,
    )
    rate_burst = _positive_float(
        environment.get("EMAIL_RELAY_RATE_BURST", ""),
        "EMAIL_RELAY_RATE_BURST",
        DEFAULT_RATE_BURST,
    )
    max_concurrent = _positive_int(
        environment.get("EMAIL_RELAY_MAX_CONCURRENT_SENDERS", ""),
        "EMAIL_RELAY_MAX_CONCURRENT_SENDERS",
        DEFAULT_MAX_CONCURRENT_SENDERS,
    )
    max_connections = _positive_int(
        environment.get("EMAIL_RELAY_MAX_CONNECTIONS", ""),
        "EMAIL_RELAY_MAX_CONNECTIONS",
        DEFAULT_MAX_CONNECTIONS,
    )
    connection_timeout = _positive_float(
        environment.get("EMAIL_RELAY_CONNECTION_TIMEOUT_SECONDS", ""),
        "EMAIL_RELAY_CONNECTION_TIMEOUT_SECONDS",
        DEFAULT_CONNECTION_TIMEOUT_SECONDS,
    )
    return RelayConfig(
        secret=secret,
        from_addr=from_addr,
        gmail_account=gmail_account,
        gmail_client_id=gmail_client_id,
        gmail_client_secret=gmail_client_secret,
        gmail_refresh_token=gmail_refresh_token,
        listen_port=listen_port,
        rate_per_minute=rate_per_minute,
        rate_burst=rate_burst,
        max_concurrent_senders=max_concurrent,
        max_connections=max_connections,
        connection_timeout=connection_timeout,
    )


class TokenBucket:
    def __init__(self, capacity: float, refill_per_minute: float) -> None:
        self._capacity = float(capacity)
        self._tokens = float(capacity)
        self._rate_per_second = float(refill_per_minute) / 60.0
        self._last = time.monotonic()
        self._lock = threading.Lock()

    def allow(self) -> bool:
        with self._lock:
            now = time.monotonic()
            elapsed = max(0.0, now - self._last)
            self._last = now
            self._tokens = min(self._capacity, self._tokens + elapsed * self._rate_per_second)
            if self._tokens < 1.0:
                return False
            self._tokens -= 1.0
            return True

def _post_json(
    url: str,
    body: bytes,
    content_type: str,
    timeout: float,
    extra_headers: Mapping[str, str] | None = None,
) -> tuple[int | None, dict | None]:
    headers = {"Content-Type": content_type, "Accept": "application/json"}
    if extra_headers:
        headers.update(extra_headers)
    request = urllib.request.Request(url, data=body, headers=headers, method="POST")
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            status = getattr(response, "status", None) or response.getcode()
            raw = response.read(MAX_API_RESPONSE_BYTES + 1)
    except urllib.error.HTTPError as exc:
        status = exc.code
        try:
            exc.close()
        except Exception:
            pass
        return status, None
    except Exception:
        return None, None
    if status not in (200, 401, 429) and not (500 <= int(status or 0) <= 599):
        return status, None
    if status != 200 or len(raw) > MAX_API_RESPONSE_BYTES:
        return status, None
    try:
        payload = json.loads(raw.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError):
        return status, None
    return status, payload if isinstance(payload, dict) else None

def _fetch_access_token(config: RelayConfig) -> tuple[str, float] | None:
    form = urllib.parse.urlencode(
        {
            "client_id": config.gmail_client_id,
            "client_secret": config.gmail_client_secret,
            "refresh_token": config.gmail_refresh_token,
            "grant_type": "refresh_token",
        }
    ).encode("utf-8")
    for attempt in range(GMAIL_TOKEN_ATTEMPTS):
        status, payload = _post_json(
            config.token_url,
            form,
            "application/x-www-form-urlencoded",
            config.api_timeout,
        )
        if status == 200 and isinstance(payload, dict):
            token = payload.get("access_token")
            expires_in = payload.get("expires_in")
            token_type = payload.get("token_type")
            if (
                isinstance(token, str)
                and _valid_single_line_token(token)
                and isinstance(token_type, str)
                and token_type.casefold() == "bearer"
                and isinstance(expires_in, (int, float))
                and not isinstance(expires_in, bool)
                and expires_in > 0
                and expires_in == expires_in
            ):
                return token, float(expires_in)
            return None
        transient = status is None or status == 429 or (status is not None and 500 <= status <= 599)
        if not transient or attempt + 1 >= GMAIL_TOKEN_ATTEMPTS:
            return None
        time.sleep(config.token_retry_delay)
    return None

class EmailRelayServer(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True
    request_queue_size = 64

    def __init__(self, server_address, handler_class, config: RelayConfig):
        self.config = config
        self.rate_limiter = TokenBucket(config.rate_burst, config.rate_per_minute)
        self.send_slots = threading.BoundedSemaphore(config.max_concurrent_senders)
        self.connection_slots = threading.BoundedSemaphore(config.max_connections)
        self._active_connections = 0
        self._active_lock = threading.Lock()
        self._token_lock = threading.Lock()
        self._access_token: str | None = None
        self._access_token_expires_at = 0.0
        super().__init__(server_address, handler_class)

    def invalidate_access_token(self) -> None:
        with self._token_lock:
            self._access_token = None
            self._access_token_expires_at = 0.0

    def get_access_token(self, *, force_refresh: bool = False) -> str | None:
        now = time.monotonic()
        if not force_refresh and self._access_token and now < self._access_token_expires_at:
            return self._access_token
        with self._token_lock:
            now = time.monotonic()
            if not force_refresh and self._access_token and now < self._access_token_expires_at:
                return self._access_token
            fetched = _fetch_access_token(self.config)
            if fetched is None:
                return None
            token, expires_in = fetched
            self._access_token = token
            self._access_token_expires_at = time.monotonic() + max(0.0, expires_in - 30.0)
            return token

    @property
    def active_connections(self) -> int:
        with self._active_lock:
            return self._active_connections

    def _release_connection_slot(self) -> None:
        with self._active_lock:
            if self._active_connections > 0:
                self._active_connections -= 1
                self.connection_slots.release()

    def process_request(self, request, client_address) -> None:
        # Bound pre-auth connections/threads and reject overflow before reading
        # headers; authenticated request limits alone cannot stop slowloris.
        if not self.connection_slots.acquire(blocking=False):
            try:
                request.settimeout(1.0)
                request.sendall(
                    b"HTTP/1.0 503 Service Unavailable\r\n"
                    b"Connection: close\r\n"
                    b"Content-Length: 0\r\n\r\n"
                )
            except OSError:
                pass
            finally:
                self.shutdown_request(request)
            return
        with self._active_lock:
            self._active_connections += 1
        try:
            request.settimeout(self.config.connection_timeout)
            super().process_request(request, client_address)
        except Exception:
            self._release_connection_slot()
            self.shutdown_request(request)
            raise

    def process_request_thread(self, request, client_address) -> None:
        try:
            super().process_request_thread(request, client_address)
        finally:
            self._release_connection_slot()

    def handle_error(self, request, client_address) -> None:
        # Never print exception details: request/API data could contain PII.
        sys.stderr.write("email-relay request handler error\n")
        sys.stderr.flush()


class HeaderDeadlineReader:
    """Enforce a total header deadline while preserving per-read body timeouts."""

    def __init__(self, stream, handler: "EmailRelayHandler"):
        self._stream = stream
        self._handler = handler

    def _prepare(self) -> None:
        handler = self._handler
        server = handler.server
        if not isinstance(server, EmailRelayServer):
            return
        if handler.headers_complete:
            timeout = server.config.connection_timeout
        else:
            remaining = handler.header_deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("request headers timed out")
            timeout = min(server.config.connection_timeout, remaining)
        handler.connection.settimeout(timeout)

    def readline(self, size: int = -1) -> bytes:
        self._prepare()
        return self._stream.readline(size)

    def read(self, size: int = -1) -> bytes:
        self._prepare()
        return self._stream.read(size)

    def __getattr__(self, name):
        return getattr(self._stream, name)


class EmailRelayHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"
    server_version = "alulum-email-relay"
    sys_version = ""
    headers_complete = False
    header_deadline = 0.0

    def setup(self) -> None:
        self.headers_complete = False
        self.header_deadline = time.monotonic() + self.server.config.connection_timeout
        super().setup()
        self.rfile = HeaderDeadlineReader(self.rfile, self)

    def parse_request(self) -> bool:
        try:
            return super().parse_request()
        finally:
            self.headers_complete = True

    def log_message(self, format, *args) -> None:
        return

    def _server(self) -> EmailRelayServer:
        server = self.server
        if not isinstance(server, EmailRelayServer):
            raise RuntimeError("unexpected server type")
        return server

    def _send_json(self, status: int, payload: dict) -> None:
        body = json.dumps(payload, separators=(",", ":")).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        if self.command != "HEAD":
            try:
                self.wfile.write(body)
            except BrokenPipeError:
                pass

    def _path(self) -> str:
        return self.path.split("?", 1)[0]

    def _method_not_allowed(self) -> None:
        self._send_json(405, {"error": "method_not_allowed"})

    def do_HEAD(self) -> None:
        if self._path() == "/healthz":
            self._send_json(200, {"status": "ok"})
        else:
            self._method_not_allowed()

    def do_GET(self) -> None:
        if self._path() == "/healthz":
            self._send_json(200, {"status": "ok"})
        elif self._path() == "/send":
            self._method_not_allowed()
        else:
            self._send_json(404, {"error": "not_found"})

    def do_PUT(self) -> None:
        self._method_not_allowed()

    def do_PATCH(self) -> None:
        self._method_not_allowed()

    def do_DELETE(self) -> None:
        self._method_not_allowed()

    def do_OPTIONS(self) -> None:
        self._method_not_allowed()

    def _authorized(self) -> bool:
        config = self._server().config
        supplied = self.headers.get("Authorization", "")
        expected = f"Bearer {config.secret}"
        try:
            return hmac.compare_digest(supplied.encode("utf-8"), expected.encode("utf-8"))
        except UnicodeEncodeError:
            return False

    def _read_payload(self) -> dict | None:
        raw_length = self.headers.get("Content-Length")
        try:
            length = int(raw_length) if raw_length is not None else -1
        except ValueError:
            self._send_json(400, {"error": "invalid_content_length"})
            return None
        if length <= 0:
            self._send_json(400, {"error": "invalid_content_length"})
            return None
        if length > MAX_BODY_BYTES:
            self._send_json(413, {"error": "payload_too_large"})
            return None
        try:
            raw_body = self.rfile.read(length)
            payload = json.loads(raw_body.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError, OSError):
            self._send_json(400, {"error": "invalid_json"})
            return None
        if not isinstance(payload, dict):
            self._send_json(400, {"error": "invalid_payload"})
            return None
        return payload

    def _validate_payload(self, payload: dict) -> tuple[str, str, str, str] | None:
        config = self._server().config
        fields = ("from", "to", "subject", "text", "category")
        if set(payload.keys()) != set(fields):
            self._send_json(400, {"error": "invalid_payload"})
            return None
        if any(not isinstance(payload.get(field), str) for field in fields):
            self._send_json(400, {"error": "invalid_payload"})
            return None
        from_addr = payload["from"]
        to_addr = payload["to"]
        subject = payload["subject"]
        text = payload["text"]
        category = payload["category"]
        if not _valid_email(from_addr) or from_addr.casefold() != config.from_addr.casefold():
            self._send_json(403, {"error": "sender_not_allowed"})
            return None
        if not _valid_email(to_addr):
            self._send_json(400, {"error": "invalid_recipient"})
            return None
        if not subject or len(subject) > MAX_SUBJECT_CHARS:
            self._send_json(400, {"error": "invalid_subject"})
            return None
        if not text or len(text) > MAX_TEXT_CHARS:
            self._send_json(400, {"error": "invalid_text"})
            return None
        if len(category) > MAX_CATEGORY_CHARS:
            self._send_json(400, {"error": "invalid_category"})
            return None
        if any("\r" in value or "\n" in value for value in (subject, category)):
            self._send_json(400, {"error": "invalid_header_value"})
            return None
        return from_addr, to_addr, subject, text

    def _send_via_gmail(self, to_addr: str, subject: str, text: str, category: str) -> bool:
        config = self._server().config
        server = self._server()
        try:
            message = EmailMessage()
            message["From"] = config.from_addr
            message["To"] = to_addr
            message["Subject"] = subject
            message["Date"] = formatdate(localtime=True)
            message["Message-ID"] = make_msgid(domain="alulumterpadu.sch.id")
            if category:
                message["X-Alulum-Category"] = category
            message.set_content(text)
            raw_message = base64.urlsafe_b64encode(
                message.as_bytes(policy=SMTP_POLICY)
            ).decode("ascii")
            body = json.dumps({"raw": raw_message}, separators=(",", ":")).encode("utf-8")
            for attempt in range(2):
                token = server.get_access_token(force_refresh=attempt == 1)
                if not token:
                    return False
                status, payload = _post_json(
                    config.send_url,
                    body,
                    "application/json",
                    config.api_timeout,
                    {"Authorization": f"Bearer {token}"},
                )
                if status == 401 and attempt == 0:
                    server.invalidate_access_token()
                    continue
                return status == 200 and isinstance(payload, dict) and bool(payload.get("id"))
            return False
        except Exception:
            # Suppress all transport exception details; they may contain identities or bodies.
            return False

    def do_POST(self) -> None:
        if self._path() != "/send":
            self._send_json(404, {"error": "not_found"})
            return
        if not self._authorized():
            self._send_json(401, {"error": "unauthorized"})
            return
        payload = self._read_payload()
        if payload is None:
            return
        validated = self._validate_payload(payload)
        if validated is None:
            return
        _from_addr, to_addr, subject, text = validated
        category = payload["category"]
        server = self._server()
        if not server.rate_limiter.allow():
            self._send_json(429, {"error": "rate_limited"})
            return
        if not server.send_slots.acquire(blocking=False):
            self._send_json(503, {"error": "busy"})
            return
        try:
            ok = self._send_via_gmail(to_addr, subject, text, category)
        finally:
            server.send_slots.release()
        if not ok:
            self._send_json(502, {"error": "email_delivery_failed"})
            return
        self._send_json(200, {"status": "accepted"})


def make_server(config: RelayConfig, host: str = "0.0.0.0", port: int | None = None) -> EmailRelayServer:
    return EmailRelayServer(
        (host, config.listen_port if port is None else port),
        EmailRelayHandler,
        config,
    )


def main() -> int:
    try:
        config = load_config(os.environ)
    except ValueError as exc:
        # Configuration errors are safe summary messages (no secret values).
        sys.stderr.write(f"email-relay configuration error: {exc}\n")
        return 1
    server = make_server(config)
    sys.stdout.write(f"email-relay listening port={config.listen_port}\n")
    sys.stdout.flush()
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
