#!/usr/bin/env python3
"""Tiny S3-compatible loopback fake server for disposable backup drills.

Not a production service. Supports path-style PUT/GET/HEAD/DELETE and
ListObjectsV2 with conditional If-None-Match: * PUTs. It requires a SigV4
Authorization header shape but does not validate the signature; only use on
127.0.0.1 with a temporary directory.
"""
from __future__ import annotations

import argparse
import hashlib
import ipaddress
import os
import re
import signal
import sys
import urllib.parse
import xml.etree.ElementTree as ET
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from xml.sax.saxutils import escape

ROOT: Path
REQUEST_LOG: Path | None = None

def valid_bucket_name(bucket: str) -> bool:
    if not re.fullmatch(r"[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]", bucket) or ".." in bucket:
        return False
    try:
        ipaddress.ip_address(bucket)
    except ValueError:
        return True
    return False

def record_request(method: str) -> None:
    if REQUEST_LOG is not None:
        with open(REQUEST_LOG, "a", encoding="utf-8") as log:
            log.write(method + "\n")

def xml_error(code: str, message: str = "") -> bytes:
    return f'<?xml version="1.0" encoding="UTF-8"?><Error><Code>{escape(code)}</Code><Message>{escape(message)}</Message></Error>'.encode()


def safe_object_path(path: str) -> tuple[str, str] | None:
    decoded = urllib.parse.unquote(path)
    if not decoded.startswith("/"):
        return None
    parts = decoded[1:].split("/")
    if not parts or not parts[0]:
        return None
    bucket = parts[0]
    if not valid_bucket_name(bucket):
        return None
    if len(parts) == 1:
        return bucket, ""
    key_parts = parts[1:]
    for part in key_parts:
        if part in ("", ".", ".."):
            return None
    key = "/".join(key_parts)
    return bucket, key


def bucket_dir(bucket: str) -> Path:
    return ROOT / bucket


def object_path(bucket: str, key: str) -> Path:
    bdir = bucket_dir(bucket).resolve()
    target = (bdir / key).resolve()
    if bdir != target and bdir not in target.parents:
        raise ValueError("path escape")
    return target


class Handler(BaseHTTPRequestHandler):
    server_version = "fake-r2"
    sys_version = ""

    def log_message(self, fmt, *args):
        return

    def _authorized(self) -> bool:
        auth = self.headers.get("Authorization", "")
        return (
            auth.startswith("AWS4-HMAC-SHA256 ")
            and "SignedHeaders=" in auth
            and "Signature=" in auth
            and bool(self.headers.get("x-amz-date"))
            and bool(self.headers.get("x-amz-content-sha256"))
        )

    def _send(self, status: int, body: bytes = b"", content_type: str = "application/xml", extra: dict | None = None):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        if extra:
            for k, v in extra.items():
                self.send_header(k, v)
        self.end_headers()
        if body and self.command != "HEAD":
            self.wfile.write(body)

    def _error(self, status: int, code: str):
        self._send(status, xml_error(code))

    def _parsed(self):
        parsed = urllib.parse.urlsplit(self.path)
        obj = safe_object_path(parsed.path)
        return parsed, obj

    def do_PUT(self):
        record_request(self.command)
        if not self._authorized():
            self._error(403, "AccessDenied")
            return
        _, obj = self._parsed()
        if obj is None or obj[1] == "":
            self._error(400, "InvalidRequest")
            return
        bucket, key = obj
        bdir = bucket_dir(bucket)
        if not bdir.is_dir():
            self._error(404, "NoSuchBucket")
            return
        try:
            target = object_path(bucket, key)
            if not target.parent.is_dir():
                target.parent.mkdir(parents=True, exist_ok=True)
            if self.headers.get("If-None-Match") == "*" and target.exists():
                self._error(412, "PreconditionFailed")
                return
            length = int(self.headers.get("Content-Length") or "0")
            data = self.rfile.read(length)
            tmp = target.with_name(target.name + f".{os.getpid()}.tmp")
            with open(tmp, "wb") as f:
                f.write(data)
            os.replace(tmp, target)
            etag = hashlib.md5(data).hexdigest()
            self._send(200, b"", extra={"ETag": f'"{etag}"'})
        except ValueError:
            self._error(400, "InvalidRequest")

    def do_HEAD(self):
        record_request(self.command)
        if not self._authorized():
            self._error(403, "AccessDenied")
            return
        _, obj = self._parsed()
        if obj is None:
            self._error(400, "InvalidRequest")
            return
        bucket, key = obj
        if not bucket_dir(bucket).is_dir():
            self._error(404, "NoSuchBucket")
            return
        if key == "":
            self._send(200)
            return
        try:
            target = object_path(bucket, key)
        except ValueError:
            self._error(400, "InvalidRequest")
            return
        if not target.is_file():
            self._error(404, "NoSuchKey")
            return
        size = target.stat().st_size
        self.send_response(200)
        self.send_header("Content-Type", "application/octet-stream")
        self.send_header("Content-Length", str(size))
        self.end_headers()

    def do_GET(self):
        record_request(self.command)
        if not self._authorized():
            self._error(403, "AccessDenied")
            return
        parsed, obj = self._parsed()
        if obj is None:
            self._error(400, "InvalidRequest")
            return
        bucket, key = obj
        bdir = bucket_dir(bucket)
        if not bdir.is_dir():
            self._error(404, "NoSuchBucket")
            return
        query = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
        if query.get("list-type", [""])[0] == "2":
            prefix = query.get("prefix", [""])[0]
            rows = []
            for path in sorted(bdir.rglob("*")):
                if path.is_file():
                    rel = path.relative_to(bdir).as_posix()
                    if rel.startswith(prefix):
                        rows.append((rel, path.stat().st_size))
            chunks = ['<?xml version="1.0" encoding="UTF-8"?>',
                      '<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">',
                      '<IsTruncated>false</IsTruncated>']
            for rel, size in rows:
                chunks.append(f"<Contents><Key>{escape(rel)}</Key><Size>{size}</Size></Contents>")
            chunks.append("</ListBucketResult>")
            self._send(200, "".join(chunks).encode())
            return
        if key == "":
            self._error(400, "InvalidRequest")
            return
        try:
            target = object_path(bucket, key)
        except ValueError:
            self._error(400, "InvalidRequest")
            return
        if not target.is_file():
            self._error(404, "NoSuchKey")
            return
        data = target.read_bytes()
        self._send(200, data, content_type="application/octet-stream", extra={"ETag": f'"{hashlib.md5(data).hexdigest()}"'})

    def do_DELETE(self):
        record_request(self.command)
        if not self._authorized():
            self._error(403, "AccessDenied")
            return
        _, obj = self._parsed()
        if obj is None or obj[1] == "":
            self._error(400, "InvalidRequest")
            return
        bucket, key = obj
        if not bucket_dir(bucket).is_dir():
            self._error(404, "NoSuchBucket")
            return
        try:
            target = object_path(bucket, key)
        except ValueError:
            self._error(400, "InvalidRequest")
            return
        try:
            target.unlink()
        except FileNotFoundError:
            pass
        parent = target.parent
        root = bucket_dir(bucket).resolve()
        while parent != root and parent.is_dir():
            try:
                parent.rmdir()
            except OSError:
                break
            parent = parent.parent
        self._send(204)


def main() -> None:
    global ROOT
    parser = argparse.ArgumentParser()
    global REQUEST_LOG
    parser.add_argument("--root", required=True)
    parser.add_argument("--port", type=int, default=0)
    parser.add_argument("--port-file", required=True)
    parser.add_argument("--request-log", default="")
    parser.add_argument("--bucket", action="append", default=[])
    args = parser.parse_args()
    ROOT = Path(args.root).resolve()
    ROOT.mkdir(parents=True, exist_ok=True)
    for bucket in args.bucket:
        if bucket:
            if not valid_bucket_name(bucket):
                parser.error("invalid --bucket name")
            (ROOT / bucket).mkdir(parents=True, exist_ok=True)
    if args.request_log:
        REQUEST_LOG = Path(args.request_log)
        REQUEST_LOG.parent.mkdir(parents=True, exist_ok=True)
        REQUEST_LOG.write_text("", encoding="utf-8")
    server = ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    actual_port = server.server_address[1]
    port_path = Path(args.port_file)
    port_path.write_text(f"{actual_port}\n")
    os.chmod(port_path, 0o600)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
    try:
        server.serve_forever()
    except (KeyboardInterrupt, SystemExit):
        pass
    finally:
        server.server_close()


if __name__ == "__main__":
    main()
