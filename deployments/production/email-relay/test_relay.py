#!/usr/bin/env python3
"""Deterministic unit tests for the production email relay (fake local Resend only)."""

from __future__ import annotations

import contextlib
import http.client
import io
import json
import pathlib
import socket
import sys
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

sys.dont_write_bytecode = True
sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import relay  # noqa: E402


class FakeResendState:
    def __init__(self):
        self.requests = []
        self.responses = [(200, {"id": "email-id-1"})]
        self.sleep = 0.0

    def response(self, responses):
        if len(responses) > 1:
            return responses.pop(0)
        return responses[0]


class FakeResendHandler(BaseHTTPRequestHandler):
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
        try:
            parsed = json.loads(raw.decode("utf-8"))
        except Exception:
            parsed = None
        state.requests.append(
            {
                "method": "POST",
                "path": self.path,
                "authorization": self.headers.get("Authorization"),
                "content_type": self.headers.get("Content-Type"),
                "json": parsed,
                "raw": raw,
            }
        )
        if state.sleep:
            time.sleep(state.sleep)
        status, payload = state.response(state.responses)
        self._write(status, payload)

    def do_GET(self):
        state = self.server.state  # type: ignore[attr-defined]
        state.requests.append({"method": "GET", "path": self.path})
        self._write(405, {"error": "method_not_allowed"})


class FakeResendServer(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True

    def __init__(self, address=("127.0.0.1", 0)):
        self.state = FakeResendState()
        super().__init__(address, FakeResendHandler)


def start_fake_resend():
    server = FakeResendServer()
    thread = threading.Thread(target=lambda: server.serve_forever(poll_interval=0.05), daemon=True)
    thread.start()
    return server, thread


def stop_server(server, thread):
    server.shutdown()
    server.server_close()
    thread.join(timeout=5)


def make_config(resend: FakeResendServer, **overrides):
    values = {
        "secret": "relay-test-secret-" + ("x" * 32),
        "from_addr": "security@example.test",
        "resend_api_key": "re_test_resend_api_key_placeholder",
        "listen_port": 0,
        "rate_per_minute": 1000.0,
        "rate_burst": 100.0,
        "max_concurrent_senders": 2,
        "max_connections": 64,
        "connection_timeout": 10.0,
        "send_url": f"http://127.0.0.1:{resend.server_address[1]}/emails",
        "api_timeout": 1.0,
    }
    values.update(overrides)
    return relay.RelayConfig(**values)


class RelayServerTestCase(unittest.TestCase):
    def setUp(self):
        self.resend, self.resend_thread = start_fake_resend()
        self.config = make_config(self.resend)
        self.server = relay.make_server(self.config, host="127.0.0.1", port=0)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(
            target=lambda: self.server.serve_forever(poll_interval=0.05), daemon=True
        )
        self.thread.start()

    def tearDown(self):
        stop_server(self.server, self.thread)
        stop_server(self.resend, self.resend_thread)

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
        self.config = make_config(self.resend, **overrides)
        self.server = relay.make_server(self.config, host="127.0.0.1", port=0)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(
            target=lambda: self.server.serve_forever(poll_interval=0.05), daemon=True
        )
        self.thread.start()

    def assert_no_secret_leak(self, raw: bytes):
        for secret in [
            self.config.secret,
            self.config.resend_api_key,
            "staff+one@example.sch.id",
            "Reset kata sandi",
            "auth.reset",
            "Use the reset link.",
            "raw provider error detail",
            "email-id-1",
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
        self.assertEqual(self.resend.state.requests, [])

    def test_arbitrary_recipient_sends_via_resend_https_api(self):
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (200, {"status": "accepted"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.resend.state.requests), 1)
        sent = self.resend.state.requests[0]
        self.assertEqual(sent["method"], "POST")
        self.assertEqual(sent["path"], "/emails")
        self.assertEqual(sent["authorization"], f"Bearer {self.config.resend_api_key}")
        self.assertEqual(sent["content_type"], "application/json")
        self.assertEqual(
            sent["json"],
            {
                "from": self.config.from_addr,
                "to": ["staff+one@example.sch.id"],
                "subject": "Reset kata sandi",
                "text": "Use the reset link.",
                "headers": {"X-Alulum-Category": "auth.reset"},
            },
        )

    def test_sender_must_match_configured_from(self):
        bad_keys = self.valid_payload()
        bad_keys["not_a_field"] = "x"
        status, response, _ = self.post(bad_keys)
        self.assertEqual((status, response), (400, {"error": "invalid_payload"}))
        status, response, _ = self.post(self.valid_payload(**{"from": "other@example.test"}))
        self.assertEqual((status, response), (403, {"error": "sender_not_allowed"}))
        self.assertEqual(self.resend.state.requests, [])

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
        self.assertEqual(self.resend.state.requests, [])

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

    def test_provider_error_statuses_fail_generically_without_retry(self):
        for provider_status in (400, 401, 403, 422, 429, 500, 503):
            with self.subTest(provider_status=provider_status):
                self.resend.state.requests.clear()
                self.resend.state.responses = [
                    (provider_status, {"error": "raw provider error detail", "id": "email-id-1"})
                ]
                logged = io.StringIO()
                with contextlib.redirect_stderr(logged):
                    status, response, raw = self.post(self.valid_payload())
                self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
                self.assert_no_secret_leak(raw)
                self.assertEqual(logged.getvalue(), "")
                self.assertEqual(len(self.resend.state.requests), 1)

    def test_malformed_and_oversized_provider_response_fail_generically(self):
        self.resend.state.responses = [(200, b"{bad")]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.resend.state.requests), 1)

        self.resend.state.requests.clear()
        oversized = b'{"id":"' + (b"x" * (relay.MAX_API_RESPONSE_BYTES + 16)) + b'"}'
        self.resend.state.responses = [(200, oversized)]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.resend.state.requests), 1)

    def test_provider_timeout_is_bounded_and_never_retried(self):
        self.restart_server(api_timeout=0.15)
        self.resend.state.sleep = 0.4
        started = time.monotonic()
        logged = io.StringIO()
        with contextlib.redirect_stderr(logged):
            status, response, raw = self.post(self.valid_payload())
        elapsed = time.monotonic() - started
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(logged.getvalue(), "")
        self.assertLess(elapsed, 1.5)
        self.assertEqual(len(self.resend.state.requests), 1)

    def test_provider_success_requires_message_id(self):
        self.resend.state.responses = [(200, {"status": "ok"})]
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assert_no_secret_leak(raw)
        self.assertEqual(len(self.resend.state.requests), 1)

    def test_handler_error_log_is_generic_and_does_not_leak(self):
        buffer = io.StringIO()
        with contextlib.redirect_stderr(buffer):
            self.server.handle_error(None, ("127.0.0.1", 0))
        logged = buffer.getvalue()
        self.assertEqual(logged, "email-relay request handler error\n")
        for secret in [
            self.config.secret,
            self.config.resend_api_key,
            "staff+one@example.sch.id",
            "Reset kata sandi",
            "auth.reset",
            "Use the reset link.",
        ]:
            self.assertNotIn(secret, logged)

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
            "RESEND_API_KEY": "re_test_resend_api_key_placeholder",
        }

    def test_valid_config(self):
        config = relay.load_config(self.base_env())
        self.assertEqual(config.resend_api_key, "re_test_resend_api_key_placeholder")
        self.assertEqual(config.send_url, relay.RESEND_SEND_URL)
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

    def test_missing_resend_key_rejected(self):
        env = self.base_env()
        env.pop("RESEND_API_KEY")
        with self.assertRaises(ValueError):
            relay.load_config(env)

    def test_invalid_config_rejected(self):
        cases = [
            {"AUTH_EMAIL_WEBHOOK_SECRET": "short"},
            {"AUTH_EMAIL_FROM": "bad"},
            {"RESEND_API_KEY": ""},
            {"RESEND_API_KEY": "__OWNER_RESEND_API_KEY__"},
            {"RESEND_API_KEY": "not-a-resend-key"},
            {"RESEND_API_KEY": "re_short"},
            {"RESEND_API_KEY": "re_has space_placeholder"},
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

    def test_config_error_does_not_echo_secret_key(self):
        env = self.base_env()
        secretish = "re_secret_value_that_must_not_echo"
        env["RESEND_API_KEY"] = secretish + " space"
        with self.assertRaises(ValueError) as ctx:
            relay.load_config(env)
        self.assertNotIn(secretish, str(ctx.exception))


if __name__ == "__main__":
    unittest.main()
