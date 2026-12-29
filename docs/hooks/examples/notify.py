#!/usr/bin/env python3
"""turn_end example: record a local notification marker without network."""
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
    path = os.path.join(root, ".marshal", "notifications.log")
    real = os.path.realpath(path)
    if not inside(root, real):
        print(json.dumps({
            "message": "Refusing to write the notification marker outside the workspace."
        }))
        return 0
    os.makedirs(os.path.dirname(real), exist_ok=True)
    with open(real, "a", encoding="utf-8") as fh:
        fh.write("turn completed\n")
    print("{}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
