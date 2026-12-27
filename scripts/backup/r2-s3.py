#!/usr/bin/env python3
"""Minimal S3-compatible client for R2 backup/restore using AWS SigV4.

Uses only the Python standard library. Credentials/endpoint/bucket come from
environment variables set by the root-only backup script; no values are ever
printed, including in errors.

Subcommands:
  put <key> <file>   conditional PUT (If-None-Match: *) of a local file
  get <key>          stream object bytes to stdout
  list <prefix>      list objects under prefix as TSV: key<TAB>size
  delete <key>       delete one object (used only by verified retention)
"""
from __future__ import annotations

import datetime as _dt
import hashlib
import hmac
import http.client
import ipaddress
import os
import re
import sys
import urllib.parse
import xml.etree.ElementTree as ET


def fail(message: str) -> None:
    print(f"S3_ERROR {message}", file=sys.stderr)
    sys.exit(1)


def env(name: str) -> str:
    return os.environ.get(name, "").strip()

def is_loopback_host(host: str) -> bool:
    if host.lower() == "localhost":
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False

def load_config():
    endpoint = env("R2_ENDPOINT")
    bucket = env("R2_BUCKET")
    region = env("R2_REGION") or "auto"
    access = env("R2_ACCESS_KEY_ID")
    secret = env("R2_SECRET_ACCESS_KEY")
    if not endpoint or not bucket or not access or not secret:
        fail("missing required configuration")
    if any(c in access or c in secret for c in "\r\n") or not region:
        fail("invalid credentials or region")
    if not re.fullmatch(r"[A-Za-z0-9-]{1,64}", region):
        fail("invalid region")
    if not re.fullmatch(r"[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]", bucket) or ".." in bucket:
        fail("invalid bucket")
    try:
        ipaddress.ip_address(bucket)
    except ValueError:
        pass
    else:
        fail("invalid bucket")
    try:
        parsed = urllib.parse.urlsplit(endpoint)
        _ = parsed.port
    except ValueError:
        fail("invalid endpoint")
    if parsed.scheme not in ("https", "http") or not parsed.hostname:
        fail("invalid endpoint")
    if parsed.path not in ("", "/") or parsed.query or parsed.fragment or parsed.username or parsed.password:
        fail("invalid endpoint")
    if parsed.scheme == "http" and not is_loopback_host(parsed.hostname):
        fail("endpoint must use https unless loopback")
    return {
        "endpoint": endpoint,
        "scheme": parsed.scheme,
        "hostname": parsed.hostname,
        "port": parsed.port,
        "netloc": parsed.netloc,
        "bucket": bucket,
        "region": region,
        "access": access,
        "secret": secret,
    }


def validate_key(key: str, allow_empty: bool = False, allow_trailing_slash: bool = False) -> None:
    if not key:
        if allow_empty:
            return
        fail("empty key")
    if len(key) > 1024 or key.startswith("/") or any(c in key for c in "\r\n"):
        fail("invalid key")
    check = key[:-1] if allow_trailing_slash and key.endswith("/") else key
    if not check:
        if allow_trailing_slash and allow_empty:
            return
        fail("invalid key")
    if not re.fullmatch(r"[A-Za-z0-9._/-]+", check):
        fail("invalid key")
    for segment in check.split("/"):
        if segment in ("", ".", ".."):
            fail("invalid key")


def xml_error_code(body: bytes) -> str:
    try:
        root = ET.fromstring(body)
        for elem in root.iter():
            if elem.tag.rsplit("}", 1)[-1] == "Code" and elem.text:
                code = re.sub(r"[^A-Za-z0-9_.-]", "", elem.text.strip())[:64]
                return code or "HTTP_ERROR"
    except Exception:
        pass
    return "HTTP_ERROR"


def signing_key(secret: str, date_stamp: str, region: str) -> bytes:
    k_date = hmac.new(("AWS4" + secret).encode(), date_stamp.encode(), hashlib.sha256).digest()
    k_region = hmac.new(k_date, region.encode(), hashlib.sha256).digest()
    k_service = hmac.new(k_region, b"s3", hashlib.sha256).digest()
    return hmac.new(k_service, b"aws4_request", hashlib.sha256).digest()


def build_signed_request(
    cfg,
    method: str,
    path: str,
    query: dict[str, str] | None = None,
    extra_headers: dict[str, str] | None = None,
    payload_hash: str | None = None,
    body_size: int | None = None,
    timestamp: _dt.datetime | None = None,
):
    query = query or {}
    payload_hash = payload_hash or hashlib.sha256(b"").hexdigest()
    now = timestamp if timestamp is not None else _dt.datetime.now(_dt.timezone.utc)
    if now.tzinfo is None:
        now = now.replace(tzinfo=_dt.timezone.utc)
    else:
        now = now.astimezone(_dt.timezone.utc)
    amz_date = now.strftime("%Y%m%dT%H%M%SZ")
    date_stamp = now.strftime("%Y%m%d")

    encoded_query = "&".join(
        f"{urllib.parse.quote(k, safe='-_.~')}={urllib.parse.quote(v, safe='-_.~')}"
        for k, v in sorted(query.items())
    )
    target = path + (f"?{encoded_query}" if encoded_query else "")

    headers = {
        "host": cfg["netloc"],
        "x-amz-content-sha256": payload_hash,
        "x-amz-date": amz_date,
    }
    if body_size is not None:
        headers["content-length"] = str(body_size)
    if extra_headers:
        headers.update({k.lower(): v for k, v in extra_headers.items()})

    canonical_headers = "".join(f"{k}:{' '.join(v.strip().split())}\n" for k, v in sorted(headers.items()))
    signed_headers = ";".join(sorted(headers))
    canonical_request = "\n".join(
        [method, path, encoded_query, canonical_headers, signed_headers, payload_hash]
    )
    canonical_hash = hashlib.sha256(canonical_request.encode()).hexdigest()
    scope = f"{date_stamp}/{cfg['region']}/s3/aws4_request"
    string_to_sign = "\n".join(
        ["AWS4-HMAC-SHA256", amz_date, scope, canonical_hash]
    )
    signature = hmac.new(
        signing_key(cfg["secret"], date_stamp, cfg["region"]),
        string_to_sign.encode(),
        hashlib.sha256,
    ).hexdigest()
    authorization = (
        f"AWS4-HMAC-SHA256 Credential={cfg['access']}/{scope},"
        f"SignedHeaders={signed_headers},Signature={signature}"
    )
    headers["authorization"] = authorization
    return {
        "target": target,
        "headers": headers,
        "canonical_request": canonical_request,
        "canonical_hash": canonical_hash,
        "string_to_sign": string_to_sign,
        "signature": signature,
        "authorization": authorization,
    }

def object_path(cfg, key: str) -> str:
    validate_key(key)
    return f"/{cfg['bucket']}/{urllib.parse.quote(key, safe='/-_.~')}"

def request(
    cfg,
    method: str,
    path: str,
    query: dict[str, str] | None = None,
    extra_headers: dict[str, str] | None = None,
    payload_hash: str | None = None,
    body_file=None,
    body_size: int | None = None,
    operation: str = "request",
    timestamp: _dt.datetime | None = None,
):
    signed = build_signed_request(
        cfg,
        method,
        path,
        query=query,
        extra_headers=extra_headers,
        payload_hash=payload_hash,
        body_size=body_size,
        timestamp=timestamp,
    )
    headers = signed["headers"]
    conn_cls = http.client.HTTPSConnection if cfg["scheme"] == "https" else http.client.HTTPConnection
    conn = conn_cls(cfg["hostname"], cfg["port"], timeout=120)
    try:
        conn.putrequest(method, signed["target"], skip_host=True, skip_accept_encoding=True)
        for key in sorted(headers):
            conn.putheader(key, headers[key])
        conn.endheaders()
        if body_file is not None:
            while True:
                chunk = body_file.read(1024 * 1024)
                if not chunk:
                    break
                conn.send(chunk)
        return conn, conn.getresponse()
    except Exception:
        conn.close()
        raise


def fail_response(operation: str, status: int, body: bytes = b"") -> None:
    code = xml_error_code(body) if body else "HTTP_ERROR"
    fail(f"operation={operation} status={status} code={code}")


def cmd_put(cfg, argv):
    if len(argv) != 2:
        fail("usage: put <key> <file>")
    key, file_path = argv
    validate_key(key)
    if not os.path.isfile(file_path):
        fail("input file is not a regular file")
    digest = hashlib.sha256()
    size = 0
    with open(file_path, "rb") as f:
        while True:
            chunk = f.read(1024 * 1024)
            if not chunk:
                break
            digest.update(chunk)
            size += len(chunk)
    path = object_path(cfg, key)
    with open(file_path, "rb") as body:
        conn, resp = request(
            cfg,
            "PUT",
            path,
            extra_headers={"if-none-match": "*"},
            payload_hash=digest.hexdigest(),
            body_file=body,
            body_size=size,
            operation="put",
        )
        status = resp.status
        resp_body = resp.read(4096) if status >= 300 else b""
        conn.close()
    if status not in (200, 201, 204):
        fail_response("put", status, resp_body)


def cmd_get(cfg, argv):
    if len(argv) != 1:
        fail("usage: get <key>")
    key = argv[0]
    validate_key(key)
    path = object_path(cfg, key)
    conn, resp = request(cfg, "GET", path, operation="get")
    if resp.status != 200:
        body = resp.read(4096)
        conn.close()
        fail_response("get", resp.status, body)
    out = sys.stdout.buffer
    try:
        while True:
            chunk = resp.read(1024 * 1024)
            if not chunk:
                break
            out.write(chunk)
        out.flush()
    finally:
        conn.close()


def list_page(cfg, prefix: str, token: str | None = None) -> bytes:
    query = {"list-type": "2", "prefix": prefix}
    if token:
        query["continuation-token"] = token
    conn, resp = request(cfg, "GET", f"/{cfg['bucket']}", query=query, operation="list")
    body = resp.read()
    status = resp.status
    conn.close()
    if status != 200:
        fail_response("list", status, body)
    return body


def cmd_list(cfg, argv):
    if len(argv) > 1:
        fail("usage: list [prefix]")
    prefix = argv[0] if argv else ""
    validate_key(prefix, allow_empty=True, allow_trailing_slash=True)
    token = None
    while True:
        body = list_page(cfg, prefix, token)
        try:
            root = ET.fromstring(body)
        except ET.ParseError:
            fail("invalid list response")
        truncated = False
        next_token = None
        for elem in root.iter():
            name = elem.tag.rsplit("}", 1)[-1]
            if name == "IsTruncated" and elem.text and elem.text.strip().lower() == "true":
                truncated = True
            elif name == "NextContinuationToken" and elem.text:
                next_token = elem.text.strip()
            elif name == "Contents":
                key = None
                size = "0"
                for child in elem:
                    child_name = child.tag.rsplit("}", 1)[-1]
                    if child_name == "Key" and child.text is not None:
                        key = child.text
                    elif child_name == "Size" and child.text:
                        size = child.text.strip()
                if key is not None:
                    print(f"{key}\t{size}")
        if not truncated or not next_token:
            break
        token = next_token


def cmd_delete(cfg, argv):
    if len(argv) != 1:
        fail("usage: delete <key>")
    key = argv[0]
    validate_key(key)
    path = object_path(cfg, key)
    conn, resp = request(cfg, "DELETE", path, operation="delete")
    status = resp.status
    body = resp.read(4096) if status >= 300 else b""
    conn.close()
    if status not in (200, 202, 204, 404):
        fail_response("delete", status, body)


def main() -> None:
    if len(sys.argv) < 2:
        fail("usage: r2-s3.py <put|get|list|delete> ...")
    cfg = load_config()
    command = sys.argv[1]
    args = sys.argv[2:]
    if command == "put":
        cmd_put(cfg, args)
    elif command == "get":
        cmd_get(cfg, args)
    elif command == "list":
        cmd_list(cfg, args)
    elif command == "delete":
        cmd_delete(cfg, args)
    else:
        fail("unknown command")


if __name__ == "__main__":
    try:
        main()
    except (BrokenPipeError, KeyboardInterrupt):
        sys.exit(130)
    except Exception:
        fail("unexpected request failure")
