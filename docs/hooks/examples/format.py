#!/usr/bin/env python3
"""post_tool_use example: format a validated in-workspace Go target.

Reads one v1 event on stdin and writes one response object on stdout.
"""
import json
import os
import subprocess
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
    if event.get("event") != "post_tool_use":
        print("{}")
        return 0
    result = event.get("result") or {}
    if not result.get("success"):
        print("{}")
        return 0
    work = event.get("work_dir") or os.getcwd()
    root = os.path.realpath(work)
    args = event.get("args") or {}
    raw = args.get("path")
    candidates = [raw] if isinstance(raw, str) and raw else []
    for item in result.get("modified_files") or []:
        if isinstance(item, str) and item and item not in candidates:
            candidates.append(item)
    formatted = []
    for rel in candidates:
        if os.path.isabs(rel):
            lexical = os.path.normpath(rel)
        else:
            lexical = os.path.normpath(os.path.join(root, rel))
        target = os.path.realpath(lexical)
        if not inside(root, target):
            continue
        if not target.endswith(".go") or not os.path.isfile(target):
            continue
        display = os.path.relpath(target, root).replace(os.sep, "/")
        try:
            proc = subprocess.run(
                ["gofmt", "-w", target], capture_output=True, text=True
            )
        except (OSError, subprocess.SubprocessError) as exc:
            print(json.dumps({
                "message": "gofmt could not run for " + display + ": " + str(exc)[:200]
            }))
            return 0
        if proc.returncode != 0:
            print(json.dumps({
                "message": "gofmt failed for " + display + ": " + proc.stderr.strip()[:200]
            }))
            return 0
        formatted.append(display)
    if formatted:
        print(json.dumps({"message": "Formatted " + ", ".join(formatted)}))
    else:
        print("{}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
