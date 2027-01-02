#!/usr/bin/env python3
"""turn_end example: request a continuation when fixture bindings are stale."""
import json
import os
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
    if event.get("event") != "turn_end":
        print("{}")
        return 0
    work = event.get("work_dir") or os.getcwd()
    root = os.path.realpath(work)
    marker = os.path.join(root, "fixtures", "bindings.stale")
    real = os.path.realpath(marker)
    if not inside(root, real):
        print(json.dumps({
            "message": "Refusing to read fixture bindings outside the workspace."
        }))
        return 0
    if os.path.isfile(marker):
        print(json.dumps({
            "continue": True,
            "message": "Fixture bindings are stale; regenerate them before finishing."
        }))
        return 0
    print("{}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
