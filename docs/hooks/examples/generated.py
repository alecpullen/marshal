#!/usr/bin/env python3
"""pre_tool_use example: deny writes to generated sources before dispatch."""
import json
import os
import posixpath
import sys


def inside(root, target):
    try:
        return os.path.commonpath([root, target]) == root
    except ValueError:
        return False


def relative_paths(root, rel):
    """Return the lexical and real in-workspace relative paths for rel.

    A symlink inside the workspace may alias a generated file under another
    name, so both the authored path and the resolved target are checked.
    Returns (paths, error_reason).
    """
    lexical = posixpath.normpath(rel.replace(os.sep, "/"))
    target = os.path.realpath(os.path.join(root, rel))
    if not inside(root, target):
        return None, "symlink"
    real_rel = posixpath.normpath(os.path.relpath(target, root).replace(os.sep, "/"))
    return (lexical, real_rel), None


def patch_paths(text):
    """Extract target paths from a file.write_patch payload."""
    paths = []
    for raw in text.splitlines():
        line = raw.strip()
        if line.startswith("File:"):
            path = line[len("File:"):].strip()
            if path:
                paths.append(path)
        elif line.startswith("diff --git "):
            for token in line.split()[2:4]:
                if token.startswith(("a/", "b/")):
                    paths.append(token[2:])
        elif line.startswith(("--- ", "+++ ")):
            path = line[4:].split("\t", 1)[0].strip()
            if path and path != "/dev/null":
                if path.startswith(("a/", "b/")):
                    path = path[2:]
                paths.append(path)
    return paths


def event_paths(args):
    """Return the written paths for file.edit, file.write and file.write_patch."""
    paths = []
    for key in ("path", "paths", "file", "files"):
        value = args.get(key)
        if isinstance(value, str) and value:
            paths.append(value)
        elif isinstance(value, list):
            paths.extend(item for item in value if isinstance(item, str) and item)
    patch = args.get("patch")
    if isinstance(patch, str) and patch:
        paths.extend(patch_paths(patch))
    seen = set()
    unique = []
    for path in paths:
        if path not in seen:
            seen.add(path)
            unique.append(path)
    return unique


def is_generated(norm):
    parts = [p for p in norm.split("/") if p and p != "."]
    return (
        ".." in parts
        or any(p in ("generated", "gen") for p in parts)
        or norm.endswith(".gen.go")
    )


def block(reason):
    print(json.dumps({"decision": "block", "reason": reason}))
    return 0


def main():
    try:
        event = json.load(sys.stdin)
    except Exception:
        return 1
    if event.get("event") != "pre_tool_use":
        print("{}")
        return 0
    args = event.get("args") or {}
    paths = event_paths(args)
    if not paths:
        return block("Refuse a write whose target path cannot be resolved.")
    work = event.get("work_dir") or os.getcwd()
    root = os.path.realpath(work)
    for rel in paths:
        if os.path.isabs(rel):
            return block("Refuse a write outside the workspace.")
        resolved, error = relative_paths(root, rel)
        if error == "symlink":
            return block("Refuse a write through a symlink outside the workspace.")
        if any(is_generated(p) for p in resolved):
            return block("Generate this file from its source or edit the source template instead.")
    print("{}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
