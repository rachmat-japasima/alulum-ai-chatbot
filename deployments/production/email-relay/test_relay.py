#!/usr/bin/env python3
"""Deterministic unit tests for the production email relay (fake local Google only)."""

from __future__ import annotations

import base64
import email
import email.policy
import http.client
import json
import pathlib
import socket
import sys
import threading
import time
import unittest
from email.utils import parseaddr
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs

sys.dont_write_bytecode = True
sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import relay  # noqa: E402


class FakeGoogleState:
    def __init__(self):
        self.Bearer = None
        self.token_requests = []
        self.send_requests = []
        self.token_responses = [
            (200, {"access_token": "fake-access-token", "expires_in": 3600, "token_type": "Bearer"})
        ]
        self.send_responses = [(200, {"id": "msg-1"})]
        self.token_sleep = 0.0
        self.send_sleep = 0.0

    def response(self, responses):
        if len(responses) > 1:
            return responses.pop(0)
        return responses[0]


class FakeGoogleHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, format, *args):
        return

    def _write(self, status, payload):
        if isinstance(payload, bytes):
            body = payload
        else:
            body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        try:
            self.wfile.write(body)
        except (BrokenPipeError, ConnectionResetError):
            pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length)
        state = self.server.state  # type: ignore[attr-defined]
        if self.path == "/token":
            state.token_requests.append(parse_qs(raw.decode("utf-8")))
            if state.token_sleep:
                time.sleep(state.token_sleep)
            status, payload = state.response(state.token_responses)
            self._write(status, payload)
            return
        if self.path == "/send":
            try:
                parsed = json.loads(raw.decode("utf-8"))
            except Exception:
                parsed = None
            state.send_requests.append(
                {"authorization": self.headers.get("Authorization"), "json": parsed}
            )
            if state.send_sleep:
                time.sleep(state.send_sleep)
            status, payload = state.response(state.send_responses)
            self._write(status, payload)
            return
        self._write(404, {"error": "not_found"})


class FakeGoogleServer(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True

    def __init__(self, address=("127.0.0.1", 0)):
        self.state = FakeGoogleState()
        super().__init__(address, FakeGoogleHandler)


def start_fake_google():
    server = FakeGoogleServer()
    thread = threading.Thread(target=lambda: server.serve_forever(poll_interval=0.05), daemon=True)
    thread.start()
    return server, thread


def stop_server(server, thread):
    server.shutdown()
    server.server_close()
    thread.join(timeout=5)


def make_config(google: FakeGoogleServer, **overrides):
    values = {
        "secret": "relay-test-secret-" + ("x" * 32),
        "from_addr": "security@example.test",
        "gmail_account": "security@example.test",
        "gmail_client_id": "1234567890-dummy.apps.googleusercontent.com",
        "gmail_client_secret": "gmail-client-secret-test-value",
        "gmail_refresh_token": "gmail-refresh-token-test-value",
        "listen_port": 0,
        "rate_per_minute": 1000.0,
        "rate_burst": 100.0,
        "max_concurrent_senders": 2,
        "max_connections": 64,
        "connection_timeout": 10.0,
        "token_url": f"http://127.0.0.1:{google.server_address[1]}/token",
        "send_url": f"http://127.0.0.1:{google.server_address[1]}/send",
        "api_timeout": 1.0,
        "token_retry_delay": 0.0,
    }
    values.update(overrides)
    return relay.RelayConfig(**values)


class RelayServerTestCase(unittest.TestCase):
    def setUp(self):
        self.google, self.google_thread = start_fake_google()
        self.config = make_config(self.google)
        self.server = relay.make_server(self.config, host="127.0.0.1", port=0)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(
            target=lambda: self.server.serve_forever(poll_interval=0.05), daemon=True
        )
        self.thread.start()

    def tearDown(self):
        stop_server(self.server, self.thread)
        stop_server(self.google, self.google_thread)

    def request(self, method, path, body=None, headers=None):
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=5)
        conn.request(method, path, body=body, headers=headers or {})
        response = conn.getresponse()
        raw = response.read()
        conn.close()
        try:
            parsed = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            parsed = None
        return response.status, parsed, raw

    def post(self, payload, secret=None, extra_headers=None):
        secret = self.config.secret if secret is None else secret
        body = json.dumps(payload).encode("utf-8")
        headers = {
            "Content-Type": "application/json",
            "Authorization": f"Bearer {secret}",
        }
        if extra_headers:
            headers.update(extra_headers)
        return self.request("POST", "/send", body=body, headers=headers)

    def valid_payload(self, **overrides):
        payload = {
            "from": self.config.from_addr,
            "to": "staff+one@example.sch.id",
            "subject": "Reset kata sandi",
            "text": "Use the reset link.",
            "category": "auth.reset",
        }
        payload.update(overrides)
        return payload

    def restart_server(self, **overrides):
        stop_server(self.server, self.thread)
        self.config = make_config(self.google, **overrides)
        self.server = relay.make_server(self.config, host="127.0.0.1", port=0)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(
            target=lambda: self.server.serve_forever(poll_interval=0.05), daemon=True
        )
        self.thread.start()

    def assert_no_secret_leak(self, raw: bytes):
        for secret in [
            self.config.secret,
            self.config.gmail_client_secret,
            self.config.gmail_refresh_token,
            "fake-access-token",
            "staff+one@example.sch.id",
            "secret smtp failure",
            "raw google error detail",
        ]:
            self.assertNotIn(secret.encode("utf-8"), raw)

    def test_healthz_and_wrong_methods(self):
        status, payload, _ = self.request("GET", "/healthz")
        self.assertEqual(status, 200)
        self.assertEqual(payload, {"status": "ok"})
        status, payload, _ = self.request("GET", "/send")
        self.assertEqual(status, 405)
        self.assertEqual(payload, {"error": "method_not_allowed"})
        status, payload, _ = self.request("PUT", "/send")
        self.assertEqual(status, 405)
        self.assertEqual(payload, {"error": "method_not_allowed"})

    def test_missing_or_wrong_bearer_rejected(self):
        payload = self.valid_payload()
        body = json.dumps(payload).encode("utf-8")
        status, response, _ = self.request(
            "POST", "/send", body=body, headers={"Content-Type": "application/json"}
        )
        self.assertEqual((status, response), (401, {"error": "unauthorized"}))
        status, response, _ = self.post(payload, secret="wrong-secret")
        self.assertEqual((status, response), (401, {"error": "unauthorized"}))
        self.assertEqual(self.google.state.token_requests, [])
        self.assertEqual(self.google.state.send_requests, [])

    def test_arbitrary_recipient_sends_via_gmail_api_https(self):
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (200, {"status": "accepted"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.google.state.token_requests), 1)
        token_form = self.google.state.token_requests[0]
        self.assertEqual(token_form["client_id"], [self.config.gmail_client_id])
        self.assertEqual(token_form["client_secret"], [self.config.gmail_client_secret])
        self.assertEqual(token_form["refresh_token"], [self.config.gmail_refresh_token])
        self.assertEqual(token_form["grant_type"], ["refresh_token"])
        self.assertEqual(len(self.google.state.send_requests), 1)
        sent = self.google.state.send_requests[0]
        self.assertEqual(sent["authorization"], "Bearer fake-access-token")
        raw_message = sent["json"]["raw"]
        padded = raw_message + ("=" * (-len(raw_message) % 4))
        mime = base64.urlsafe_b64decode(padded.encode("ascii"))
        message = email.message_from_bytes(mime, policy=email.policy.default)
        self.assertEqual(message["From"], self.config.from_addr)
        self.assertEqual(message["To"], "staff+one@example.sch.id")
        self.assertEqual(message["Subject"], "Reset kata sandi")
        self.assertEqual(message["X-Alulum-Category"], "auth.reset")
        self.assertIn("Use the reset link.", message.get_content())

    def test_access_token_is_cached_until_expiry(self):
        self.assertEqual(self.post(self.valid_payload())[0], 200)
        self.assertEqual(self.post(self.valid_payload())[0], 200)
        self.assertEqual(len(self.google.state.token_requests), 1)
        self.assertEqual(len(self.google.state.send_requests), 2)

    def test_sender_must_match_configured_from(self):
        bad_keys = self.valid_payload()
        bad_keys["not_a_field"] = "x"
        status, response, _ = self.post(bad_keys)
        self.assertEqual((status, response), (400, {"error": "invalid_payload"}))
        status, response, _ = self.post(self.valid_payload(**{"from": "other@example.test"}))
        self.assertEqual((status, response), (403, {"error": "sender_not_allowed"}))
        self.assertEqual(self.google.state.token_requests, [])
        self.assertEqual(self.google.state.send_requests, [])

    def test_invalid_recipient_and_header_injection_rejected(self):
        for bad_to in [
            "not-an-email",
            "a@example.test, b@example.test",
            "a@example.test\r\nBcc: x@example.test",
            "a@example.test ",
            "",
        ]:
            status, response, _ = self.post(self.valid_payload(to=bad_to))
            self.assertEqual((status, response), (400, {"error": "invalid_recipient"}))
        status, response, _ = self.post(self.valid_payload(subject="Hello\r\nBcc: x@example.test"))
        self.assertEqual((status, response), (400, {"error": "invalid_header_value"}))
        status, response, _ = self.post(self.valid_payload(category="auth\nX-Bad: yes"))
        self.assertEqual((status, response), (400, {"error": "invalid_header_value"}))
        self.assertEqual(self.google.state.send_requests, [])

    def test_invalid_json_and_oversized_body_rejected(self):
        headers = {
            "Content-Type": "application/json",
            "Authorization": f"Bearer {self.config.secret}",
        }
        status, response, _ = self.request("POST", "/send", body=b"{bad", headers=headers)
        self.assertEqual((status, response), (400, {"error": "invalid_json"}))
        status, response, _ = self.request(
            "POST",
            "/send",
            body=b"",
            headers={**headers, "Content-Length": str(relay.MAX_BODY_BYTES + 1)},
        )
        self.assertEqual((status, response), (413, {"error": "payload_too_large"}))

    def test_oauth_auth_failure_is_generic_and_does_not_retry_or_leak(self):
        self.google.state.token_responses = [(400, {"error": "raw google error detail"})]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.google.state.token_requests), 1)
        self.assertEqual(self.google.state.send_requests, [])

    def test_oauth_rate_limit_retry_is_bounded(self):
        self.google.state.token_responses = [(429, {"error": "rate"}), (200, {"access_token": "fake-access-token", "expires_in": 3600, "token_type": "Bearer"})]
        self.assertEqual(self.post(self.valid_payload())[0], 200)
        self.assertEqual(len(self.google.state.token_requests), 2)
        self.assertEqual(len(self.google.state.send_requests), 1)

    def test_oauth_retry_cap_fails_generically(self):
        self.google.state.token_responses = [(429, {"error": "rate"}), (429, {"error": "rate"})]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.google.state.token_requests), 2)
        self.assertEqual(self.google.state.send_requests, [])

    def test_send_rate_limit_does_not_retry_or_duplicate(self):
        self.google.state.send_responses = [(429, {"error": "raw google error detail"})]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.google.state.token_requests), 1)
        self.assertEqual(len(self.google.state.send_requests), 1)

    def test_send_401_refreshes_token_once(self):
        self.google.state.token_responses = [
            (200, {"access_token": "fake-access-token-1", "expires_in": 3600, "token_type": "Bearer"}),
            (200, {"access_token": "fake-access-token-2", "expires_in": 3600, "token_type": "Bearer"}),
        ]
        self.google.state.send_responses = [
            (401, {"error": "raw google error detail"}),
            (200, {"id": "msg-1"}),
        ]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (200, {"status": "accepted"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.google.state.token_requests), 2)
        self.assertEqual(len(self.google.state.send_requests), 2)
        self.assertEqual(
            [request["authorization"] for request in self.google.state.send_requests],
            ["Bearer fake-access-token-1", "Bearer fake-access-token-2"],
        )

    def test_malformed_oauth_response_fails_generically(self):
        self.google.state.token_responses = [(200, b'{"access_token":"x"')]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.google.state.token_requests), 1)
        self.assertEqual(self.google.state.send_requests, [])

    def test_malformed_gmail_response_fails_generically(self):
        self.google.state.send_responses = [(200, b"{bad")]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.google.state.send_requests), 1)

    def test_gmail_timeout_fails_generically_and_bounded(self):
        self.restart_server(api_timeout=0.15)
        self.google.state.send_sleep = 0.4
        started = time.monotonic()
        status, response, raw = self.post(self.valid_payload())
        elapsed = time.monotonic() - started
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertLess(elapsed, 1.5)
        self.assertEqual(len(self.google.state.send_requests), 1)

    def test_authenticated_rate_limit(self):
        self.restart_server(rate_burst=1.0, rate_per_minute=0.001)
        status, _, _ = self.post(self.valid_payload())
        self.assertEqual(status, 200)
        status, response, _ = self.post(self.valid_payload())
        self.assertEqual((status, response), (429, {"error": "rate_limited"}))

    def test_concurrent_send_slots_reject_busy(self):
        self.restart_server(max_concurrent_senders=1)
        self.assertTrue(self.server.send_slots.acquire(blocking=False))
        try:
            status, response, _ = self.post(self.valid_payload())
            self.assertEqual((status, response), (503, {"error": "busy"}))
        finally:
            self.server.send_slots.release()

    def test_pre_auth_connection_cap_and_socket_timeout(self):
        self.restart_server(max_connections=1, connection_timeout=0.5)
        slow = socket.create_connection(("127.0.0.1", self.port), timeout=2)
        try:
            deadline = time.monotonic() + 2
            while self.server.active_connections < 1 and time.monotonic() < deadline:
                time.sleep(0.01)
            self.assertEqual(self.server.active_connections, 1)
            rejected = socket.create_connection(("127.0.0.1", self.port), timeout=2)
            try:
                rejected.sendall(b"GET /healthz HTTP/1.0\r\n\r\n")
                data = b""
                while b"\r\n\r\n" not in data:
                    chunk = rejected.recv(1024)
                    if not chunk:
                        break
                    data += chunk
                self.assertIn(b"503 Service Unavailable", data)
            finally:
                rejected.close()
            deadline = time.monotonic() + 3
            while self.server.active_connections != 0 and time.monotonic() < deadline:
                time.sleep(0.02)
            self.assertEqual(self.server.active_connections, 0)
        finally:
            slow.close()
        status, payload, _ = self.request("GET", "/healthz")
        self.assertEqual((status, payload), (200, {"status": "ok"}))

    def test_header_deadline_releases_slowloris_slot(self):
        self.restart_server(max_connections=1, connection_timeout=0.4)
        slow = socket.create_connection(("127.0.0.1", self.port), timeout=2)
        try:
            slow.sendall(b"GET /healthz HTTP/1.0\r\n")
            deadline = time.monotonic() + 2
            while self.server.active_connections < 1 and time.monotonic() < deadline:
                time.sleep(0.01)
            self.assertEqual(self.server.active_connections, 1)
            for _ in range(8):
                time.sleep(0.1)
                try:
                    slow.sendall(b"X")
                except OSError:
                    break
            deadline = time.monotonic() + 2
            while self.server.active_connections != 0 and time.monotonic() < deadline:
                time.sleep(0.02)
            self.assertEqual(self.server.active_connections, 0)
        finally:
            slow.close()
        status, payload, _ = self.request("GET", "/healthz")
        self.assertEqual((status, payload), (200, {"status": "ok"}))


class ConfigValidationTests(unittest.TestCase):
    def base_env(self):
        return {
            "AUTH_EMAIL_WEBHOOK_SECRET": "s" * 40,
            "AUTH_EMAIL_FROM": "security@example.test",
            "GMAIL_API_ACCOUNT": "security@example.test",
            "GMAIL_API_CLIENT_ID": "1234567890-dummy.apps.googleusercontent.com",
            "GMAIL_API_CLIENT_SECRET": "gmail-client-secret-test-value",
            "GMAIL_API_REFRESH_TOKEN": "gmail-refresh-token-test-value",
        }

    def test_valid_config(self):
        config = relay.load_config(self.base_env())
        self.assertEqual(config.gmail_account, "security@example.test")
        self.assertEqual(config.token_url, relay.GMAIL_TOKEN_URL)
        self.assertEqual(config.send_url, relay.GMAIL_SEND_URL)
        self.assertEqual(config.listen_port, 8081)
        self.assertEqual(config.max_connections, 64)
        self.assertEqual(config.connection_timeout, 10.0)

    def test_legacy_smtp_only_env_is_rejected(self):
        env = {
            "AUTH_EMAIL_WEBHOOK_SECRET": "s" * 40,
            "AUTH_EMAIL_FROM": "security@example.test",
            "SMTP_HOST": "smtp.gmail.com",
            "SMTP_PORT": "587",
            "SMTP_REQUIRE_TLS": "true",
            "SMTP_USERNAME": "security@example.test",
            "SMTP_PASSWORD": "pass",
        }
        with self.assertRaises(ValueError):
            relay.load_config(env)

    def test_invalid_config_rejected(self):
        cases = [
            {"AUTH_EMAIL_WEBHOOK_SECRET": "short"},
            {"AUTH_EMAIL_FROM": "bad"},
            {"GMAIL_API_ACCOUNT": ""},
            {"GMAIL_API_ACCOUNT": "other@example.test"},
            {"GMAIL_API_CLIENT_ID": "dummy-client-id"},
            {"GMAIL_API_CLIENT_ID": "__OWNER_GMAIL_API_CLIENT_ID__"},
            {"GMAIL_API_CLIENT_SECRET": ""},
            {"GMAIL_API_CLIENT_SECRET": "has space"},
            {"GMAIL_API_REFRESH_TOKEN": ""},
            {"GMAIL_API_REFRESH_TOKEN": "line\nbreak"},
            {"EMAIL_RELAY_RATE_PER_MINUTE": "0"},
            {"EMAIL_RELAY_MAX_CONNECTIONS": "0"},
            {"EMAIL_RELAY_CONNECTION_TIMEOUT_SECONDS": "0"},
        ]
        for override in cases:
            env = self.base_env()
            env.update(override)
            with self.subTest(override=override):
                with self.assertRaises(ValueError):
                    relay.load_config(env)


if __name__ == "__main__":
    unittest.main()
