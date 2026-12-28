#!/usr/bin/env python3
"""Deterministic unit tests for the production email relay (no network/SMTP)."""

from __future__ import annotations

import http.client
import json
import pathlib
import socket
import sys
import threading
import time
import unittest

sys.dont_write_bytecode = True
sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import relay  # noqa: E402


class FakeSMTP:
    instances = []
    fail = False

    def __init__(self, host, port, timeout=None):
        self.host = host
        self.port = port
        self.timeout = timeout
        self.ehlo_calls = 0
        self.starttls_context = None
        self.login_args = None
        self.sent = []
        FakeSMTP.instances.append(self)

    def __enter__(self):
        return self

    def __exit__(self, exc_type, exc, tb):
        return False

    def ehlo(self):
        self.ehlo_calls += 1

    def starttls(self, context=None):
        self.starttls_context = context
        if FakeSMTP.fail:
            raise RuntimeError("secret smtp failure detail should not leak")

    def login(self, username, password):
        if FakeSMTP.fail:
            raise RuntimeError("secret smtp failure detail should not leak")
        self.login_args = (username, password)

    def send_message(self, message, from_addr=None, to_addrs=None):
        if FakeSMTP.fail:
            raise RuntimeError("secret smtp failure detail should not leak")
        self.sent.append((message, from_addr, to_addrs))


def make_config(**overrides):
    values = {
        "secret": "relay-test-secret-" + ("x" * 32),
        "from_addr": "security@example.test",
        "smtp_username": "security@example.test",
        "smtp_password": "smtp-test-password",
        "listen_port": 0,
        "rate_per_minute": 1000.0,
        "rate_burst": 100.0,
        "max_concurrent_senders": 2,
        "max_connections": 64,
        "connection_timeout": 10.0,
    }
    values.update(overrides)
    return relay.RelayConfig(**values)


class RelayServerTestCase(unittest.TestCase):
    def setUp(self):
        self.original_smtp = relay.smtplib.SMTP
        relay.smtplib.SMTP = FakeSMTP
        FakeSMTP.instances = []
        FakeSMTP.fail = False
        self.config = make_config()
        self.server = relay.make_server(self.config, host="127.0.0.1", port=0)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)
        relay.smtplib.SMTP = self.original_smtp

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
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)
        self.config = make_config(**overrides)
        self.server = relay.make_server(self.config, host="127.0.0.1", port=0)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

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
        status, response, _ = self.request("POST", "/send", body=body, headers={"Content-Type": "application/json"})
        self.assertEqual((status, response), (401, {"error": "unauthorized"}))
        status, response, _ = self.post(payload, secret="wrong-secret")
        self.assertEqual((status, response), (401, {"error": "unauthorized"}))
        self.assertEqual(FakeSMTP.instances, [])

    def test_arbitrary_recipient_sends_via_gmail_starttls(self):
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (200, {"status": "accepted"}))
        self.assertNotIn(self.config.secret.encode(), raw)
        self.assertNotIn(b"staff+one@example.sch.id", raw)
        self.assertEqual(len(FakeSMTP.instances), 1)
        smtp = FakeSMTP.instances[0]
        self.assertEqual((smtp.host, smtp.port), ("smtp.gmail.com", 587))
        self.assertEqual(smtp.ehlo_calls, 2)
        self.assertIsNotNone(smtp.starttls_context)
        self.assertEqual(smtp.login_args, (self.config.smtp_username, self.config.smtp_password))
        self.assertEqual(len(smtp.sent), 1)
        message, from_addr, to_addrs = smtp.sent[0]
        self.assertEqual(from_addr, self.config.from_addr)
        self.assertEqual(to_addrs, ["staff+one@example.sch.id"])
        self.assertEqual(message["From"], self.config.from_addr)
        self.assertEqual(message["To"], "staff+one@example.sch.id")
        self.assertEqual(message["Subject"], "Reset kata sandi")
        self.assertEqual(message["X-Alulum-Category"], "auth.reset")
        self.assertIn("Use the reset link.", message.get_content())

    def test_sender_must_match_configured_from(self):
        bad_keys = self.valid_payload()
        bad_keys["not_a_field"] = "x"
        status, response, _ = self.post(bad_keys)
        self.assertEqual((status, response), (400, {"error": "invalid_payload"}))
        status, response, _ = self.post(self.valid_payload(**{"from": "other@example.test"}))
        self.assertEqual((status, response), (403, {"error": "sender_not_allowed"}))
        self.assertEqual(FakeSMTP.instances, [])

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
        self.assertEqual(FakeSMTP.instances, [])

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

    def test_smtp_failure_is_generic_and_does_not_leak(self):
        FakeSMTP.fail = True
        status, response, raw = self.post(self.valid_payload())
        self.assertEqual((status, response), (502, {"error": "email_delivery_failed"}))
        self.assertNotIn(b"secret smtp failure", raw)
        self.assertNotIn(b"staff+one@example.sch.id", raw)

    def test_authenticated_rate_limit(self):
        # New server with burst 1 and negligible refill to prove 429.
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
            "SMTP_HOST": "smtp.gmail.com",
            "SMTP_PORT": "587",
            "SMTP_REQUIRE_TLS": "true",
            "SMTP_USERNAME": "security@example.test",
            "SMTP_PASSWORD": "pass",
        }

    def test_valid_config(self):
        config = relay.load_config(self.base_env())
        self.assertEqual(config.smtp_username, "security@example.test")
        self.assertEqual(config.listen_port, 8081)
        self.assertEqual(config.max_connections, 64)
        self.assertEqual(config.connection_timeout, 10.0)

    def test_invalid_config_rejected(self):
        cases = [
            {"AUTH_EMAIL_WEBHOOK_SECRET": "short"},
            {"AUTH_EMAIL_FROM": "bad"},
            {"SMTP_HOST": "smtp.other.test"},
            {"SMTP_PORT": "465"},
            {"SMTP_REQUIRE_TLS": "false"},
            {"SMTP_USERNAME": ""},
            {"SMTP_PASSWORD": "has space"},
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
