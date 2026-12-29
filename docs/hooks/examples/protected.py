#!/usr/bin/env python3
"""pre_tool_use example: deny writes to protected project configuration."""
import json
import os
import posixpath
import sys

PROTECTED = {".marshal/config.toml"}


def inside(root, target):
    try:
        return os.path.commonpath([root, target]) == root
    except ValueError:
        return False


def relative_paths(root, rel):
    """Return the lexical and real in-workspace relative paths for rel.

    A symlink inside the workspace may alias a protected file under another
    name, so both the authored path and the resolved target are checked.
    Returns (paths, error_reason).
    """
    lexical = posixpath.normpath(rel.replace(os.sep, "/"))
    target = os.path.realpath(os.path.join(root, rel))
    if not inside(root, target):
        return None, "symlink"
    real_rel = posixpath.normpath(os.path.relpath(target, root).replace(os.sep, "/"))
    return (lexical, real_rel), None


def main():
    try:
        event = json.load(sys.stdin)
    except Exception:
        return 1
    if event.get("event") != "pre_tool_use":
        print("{}")
        return 0
    args = event.get("args") or {}
    rel = args.get("path")
    if not isinstance(rel, str) or not rel:
        print("{}")
        return 0
    work = event.get("work_dir") or os.getcwd()
    root = os.path.realpath(work)
    if os.path.isabs(rel):
        print(json.dumps({
            "decision": "block",
            "reason": "Refuse a write outside the workspace."
        }))
        return 0
    paths, error = relative_paths(root, rel)
    if error == "symlink":
        print(json.dumps({
            "decision": "block",
            "reason": "Refuse a write through a symlink outside the workspace."
        }))
        return 0
    if any(p in PROTECTED for p in paths):
        print(json.dumps({
            "decision": "block",
            "reason": "Project configuration is protected; change it deliberately outside the agent."
        }))
        return 0
    print("{}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
