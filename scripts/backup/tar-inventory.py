#!/usr/bin/env python3
"""Compute safe deterministic inventory metadata for backup/restore checks.

Reads either a gzip-compressed tar stream (--tar) or a directory (--dir) and
emits only counts, byte totals, and a tree digest. File names, contents, and
link targets are hashed internally and never printed.
"""
from __future__ import annotations

import hashlib
import json
import os
import stat
import sys
import tarfile


def fail() -> None:
    print("tar-inventory failed", file=sys.stderr)
    sys.exit(1)


def rows_digest(rows: list[tuple[object, ...]]) -> str:
    digest = hashlib.sha256()
    for row in sorted(rows, key=lambda item: str(item[0])):
        digest.update(("\t".join(str(value) for value in row) + "\n").encode())
    return digest.hexdigest()


def normalize_member_name(name: str) -> str:
    while name.startswith("./"):
        name = name[2:]
    if name in ("", "."):
        return "."
    return name.rstrip("/")


def file_digest(path: str) -> str:
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def inventory_tar() -> dict[str, object]:
    rows: list[tuple[object, ...]] = []
    files = 0
    total_bytes = 0
    seen_files: dict[str, tuple[int, str]] = {}
    with tarfile.open(fileobj=sys.stdin.buffer, mode="r|gz") as archive:
        for member in archive:
            name = normalize_member_name(member.name)
            if name == ".":
                continue
            mode = member.mode & 0o7777
            if member.isdir():
                rows.append((name, "d", mode, member.uid, member.gid))
            elif member.isfile():
                extracted = archive.extractfile(member)
                if extracted is None:
                    fail()
                digest = hashlib.sha256()
                for chunk in iter(lambda: extracted.read(1024 * 1024), b""):
                    digest.update(chunk)
                rows.append(
                    (name, "f", mode, member.uid, member.gid, member.size, digest.hexdigest())
                )
                seen_files[name] = (member.size, digest.hexdigest())
                files += 1
                total_bytes += member.size
            elif member.islnk():
                target = normalize_member_name(member.linkname)
                if target not in seen_files:
                    fail()
                target_size, target_digest = seen_files[target]
                rows.append(
                    (name, "f", mode, member.uid, member.gid, target_size, target_digest)
                )
                files += 1
                total_bytes += target_size
            elif member.issym():
                rows.append((name, "l", mode, member.uid, member.gid, member.linkname))
            else:
                rows.append((name, "o", mode, member.uid, member.gid))
    return {"files": files, "bytes": total_bytes, "tree_sha256": rows_digest(rows)}


def inventory_dir(root: str) -> dict[str, object]:
    if not os.path.isdir(root) or os.path.islink(root):
        fail()
    rows: list[tuple[object, ...]] = []
    files = 0
    total_bytes = 0
    stack: list[tuple[str, str]] = [("", root)]
    while stack:
        rel_base, path = stack.pop()
        for name in sorted(os.listdir(path)):
            child = os.path.join(path, name)
            rel = os.path.join(rel_base, name) if rel_base else name
            info = os.lstat(child)
            mode = stat.S_IMODE(info.st_mode)
            if stat.S_ISLNK(info.st_mode):
                rows.append((rel, "l", mode, info.st_uid, info.st_gid, os.readlink(child)))
            elif stat.S_ISDIR(info.st_mode):
                rows.append((rel, "d", mode, info.st_uid, info.st_gid))
                stack.append((rel, child))
            elif stat.S_ISREG(info.st_mode):
                rows.append(
                    (rel, "f", mode, info.st_uid, info.st_gid, info.st_size, file_digest(child))
                )
                files += 1
                total_bytes += info.st_size
            else:
                rows.append((rel, "o", mode, info.st_uid, info.st_gid))
    return {"files": files, "bytes": total_bytes, "tree_sha256": rows_digest(rows)}


def main() -> None:
    if len(sys.argv) == 2 and sys.argv[1] == "--tar":
        result = inventory_tar()
    elif len(sys.argv) == 3 and sys.argv[1] == "--dir":
        result = inventory_dir(sys.argv[2])
    else:
        print("usage: tar-inventory.py --tar | --dir <path>", file=sys.stderr)
        sys.exit(2)
    print(json.dumps(result, sort_keys=True, separators=(",", ":")))


if __name__ == "__main__":
    try:
        main()
    except SystemExit:
        raise
    except Exception:
        fail()
