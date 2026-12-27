#!/usr/bin/env python3
"""Known-answer checks for the backup R2 SigV4 signer and bucket validation.

Expected values are hardcoded, not derived from the implementation under test:
- The AWS GET vector is the published S3 Signature Version 4 example
  (20130524T000000Z, examplebucket.s3.amazonaws.com).
- The R2 path-style PUT vector was cross-checked with an independent Go
  standard-library implementation that also reproduces the published AWS
  vector exactly.

Uses only the Python standard library and makes no network calls.
"""
from __future__ import annotations

import contextlib
import datetime as dt
import hashlib
import importlib.util
import io
import os
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent


def load_module(name: str, path: Path):
    spec = importlib.util.spec_from_file_location(name, path)
    if spec is None or spec.loader is None:
        raise AssertionError(f"cannot load {path.name}")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


@contextlib.contextmanager
def temp_env(values: dict[str, str]):
    keys = ("R2_ENDPOINT", "R2_BUCKET", "R2_REGION", "R2_ACCESS_KEY_ID", "R2_SECRET_ACCESS_KEY")
    old = {key: os.environ.get(key) for key in keys}
    try:
        for key, value in values.items():
            os.environ[key] = value
        yield
    finally:
        for key, value in old.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value


def assert_equal(actual, expected, label: str) -> None:
    if actual != expected:
        raise AssertionError(f"{label} mismatch\nEXPECTED:\n{expected}\nACTUAL:\n{actual}")


def check_aws_published_get(mod) -> None:
    with temp_env({
        "R2_ENDPOINT": "https://examplebucket.s3.amazonaws.com",
        "R2_BUCKET": "examplebucket",
        "R2_REGION": "us-east-1",
        "R2_ACCESS_KEY_ID": "AKIAIOSFODNN7EXAMPLE",
        "R2_SECRET_ACCESS_KEY": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
    }):
        cfg = mod.load_config()
    empty = hashlib.sha256(b"").hexdigest()
    signed = mod.build_signed_request(
        cfg,
        "GET",
        "/test.txt",
        extra_headers={"range": "bytes=0-9"},
        payload_hash=empty,
        timestamp=dt.datetime(2013, 5, 24, 0, 0, 0, tzinfo=dt.timezone.utc),
    )
    expected_canonical = (
        "GET\n"
        "/test.txt\n"
        "\n"
        "host:examplebucket.s3.amazonaws.com\n"
        "range:bytes=0-9\n"
        f"x-amz-content-sha256:{empty}\n"
        "x-amz-date:20130524T000000Z\n"
        "\n"
        "host;range;x-amz-content-sha256;x-amz-date\n"
        f"{empty}"
    )
    expected_sts = (
        "AWS4-HMAC-SHA256\n"
        "20130524T000000Z\n"
        "20130524/us-east-1/s3/aws4_request\n"
        "7344ae5b7ee6c3e7e6b0fe0640412a37625d1fbfff95c48bbb2dc43964946972"
    )
    expected_signature = "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
    assert_equal(signed["canonical_request"], expected_canonical, "AWS published canonical request")
    assert_equal(signed["canonical_hash"], "7344ae5b7ee6c3e7e6b0fe0640412a37625d1fbfff95c48bbb2dc43964946972", "AWS canonical hash")
    assert_equal(signed["string_to_sign"], expected_sts, "AWS published string-to-sign")
    assert_equal(signed["signature"], expected_signature, "AWS published signature")
    assert_equal(
        signed["authorization"],
        "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request,"
        "SignedHeaders=host;range;x-amz-content-sha256;x-amz-date,"
        f"Signature={expected_signature}",
        "AWS published Authorization",
    )


def check_r2_path_put(mod) -> None:
    with temp_env({
        "R2_ENDPOINT": "https://r2.example.invalid",
        "R2_BUCKET": "alulum-backup-drill",
        "R2_REGION": "auto",
        "R2_ACCESS_KEY_ID": "R2TESTACCESSKEYEXAMPLE",
        "R2_SECRET_ACCESS_KEY": "R2TEST/secret+not-real=value",
    }):
        cfg = mod.load_config()
    key = "drill/backups/20261228T000000Z/manifest.json.enc"
    payload = b"R2-2 known-answer payload\n"
    payload_hash = hashlib.sha256(payload).hexdigest()
    path = mod.object_path(cfg, key)
    assert_equal(path, "/alulum-backup-drill/drill/backups/20261228T000000Z/manifest.json.enc", "R2 path")
    signed = mod.build_signed_request(
        cfg,
        "PUT",
        path,
        extra_headers={"if-none-match": "*"},
        payload_hash=payload_hash,
        body_size=len(payload),
        timestamp=dt.datetime(2026, 12, 28, 0, 0, 0, tzinfo=dt.timezone.utc),
    )
    expected_canonical = (
        "PUT\n"
        "/alulum-backup-drill/drill/backups/20261228T000000Z/manifest.json.enc\n"
        "\n"
        "content-length:26\n"
        "host:r2.example.invalid\n"
        "if-none-match:*\n"
        f"x-amz-content-sha256:{payload_hash}\n"
        "x-amz-date:20261228T000000Z\n"
        "\n"
        "content-length;host;if-none-match;x-amz-content-sha256;x-amz-date\n"
        f"{payload_hash}"
    )
    expected_sts = (
        "AWS4-HMAC-SHA256\n"
        "20261228T000000Z\n"
        "20261228/auto/s3/aws4_request\n"
        "36c23702c14f34cfb7fd094e20222c727422ac550e58eef0f20e7e3a6df5700c"
    )
    expected_signature = "6eee5eb7793f4ebf040c0c5d052b099d4120fff47d994e2c8bc5267172d3caf7"
    assert_equal(signed["canonical_request"], expected_canonical, "R2 known-answer canonical request")
    assert_equal(signed["canonical_hash"], "36c23702c14f34cfb7fd094e20222c727422ac550e58eef0f20e7e3a6df5700c", "R2 canonical hash")
    assert_equal(signed["string_to_sign"], expected_sts, "R2 known-answer string-to-sign")
    assert_equal(signed["signature"], expected_signature, "R2 known-answer signature")
    assert_equal(
        signed["authorization"],
        "AWS4-HMAC-SHA256 Credential=R2TESTACCESSKEYEXAMPLE/20261228/auto/s3/aws4_request,"
        "SignedHeaders=content-length;host;if-none-match;x-amz-content-sha256;x-amz-date,"
        f"Signature={expected_signature}",
        "R2 known-answer Authorization",
    )


def check_loopback_http_validation(r2_s3) -> None:
    base = {
        "R2_BUCKET": "alulum-backup-drill",
        "R2_REGION": "auto",
        "R2_ACCESS_KEY_ID": "R2TESTACCESSKEYEXAMPLE",
        "R2_SECRET_ACCESS_KEY": "R2TEST/secret+not-real=value",
    }
    for endpoint in ("http://127.0.0.1:9000", "http://localhost:9000"):
        with temp_env({"R2_ENDPOINT": endpoint, **base}):
            cfg = r2_s3.load_config()
            if cfg["scheme"] != "http":
                raise AssertionError(f"loopback endpoint not accepted: {endpoint}")
    with temp_env({"R2_ENDPOINT": "http://127.evil.example:9000", **base}):
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            try:
                r2_s3.load_config()
            except SystemExit as exc:
                if exc.code == 0:
                    raise AssertionError("r2-s3.py accepted non-loopback 127.* host") from exc
            else:
                raise AssertionError("r2-s3.py accepted non-loopback 127.* host")
        if "127.evil.example" in err.getvalue():
            raise AssertionError("r2-s3.py error leaked endpoint host")


def check_ipv4_bucket_rejection(r2_s3, fake_r2) -> None:
    with temp_env({
        "R2_ENDPOINT": "https://r2.example.invalid",
        "R2_BUCKET": "192.168.0.1",
        "R2_REGION": "auto",
        "R2_ACCESS_KEY_ID": "R2TESTACCESSKEYEXAMPLE",
        "R2_SECRET_ACCESS_KEY": "R2TEST/secret+not-real=value",
    }):
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            try:
                r2_s3.load_config()
            except SystemExit as exc:
                if exc.code == 0:
                    raise AssertionError("r2-s3.py accepted IPv4 bucket") from exc
            else:
                raise AssertionError("r2-s3.py accepted IPv4 bucket")
        if "192.168.0.1" in err.getvalue():
            raise AssertionError("r2-s3.py error leaked bucket name")
    if fake_r2.safe_object_path("/192.168.0.1/k") is not None:
        raise AssertionError("fake-r2-server.py accepted IPv4 bucket")
    if fake_r2.safe_object_path("/valid-bucket/k") is None:
        raise AssertionError("fake-r2-server.py rejected valid bucket")


def main() -> None:
    r2_s3 = load_module("r2_s3", HERE / "r2-s3.py")
    fake_r2 = load_module("fake_r2", HERE / "fake-r2-server.py")
    check_aws_published_get(r2_s3)
    check_r2_path_put(r2_s3)
    check_loopback_http_validation(r2_s3)
    check_ipv4_bucket_rejection(r2_s3, fake_r2)
    print("PASS: R2 SigV4 known-answer vectors (AWS published GET + R2 path-style PUT), IPv4 bucket rejection, and strict loopback HTTP validation")


if __name__ == "__main__":
    try:
        main()
    except AssertionError as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        sys.exit(1)
