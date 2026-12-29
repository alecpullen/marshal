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
    target = os.path.realpath(os.path.join(root, rel))
    if not inside(root, target):
        print(json.dumps({
            "decision": "block",
            "reason": "Refuse a write through a symlink outside the workspace."
        }))
        return 0
    norm = posixpath.normpath(rel.replace(os.sep, "/"))
    parts = [p for p in norm.split("/") if p and p != "."]
    if ".." in parts or any(p in ("generated", "gen") for p in parts) or norm.endswith(".gen.go"):
        print(json.dumps({
            "decision": "block",
            "reason": "Generate this file from its source or edit the source template instead."
        }))
        return 0
    print("{}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
