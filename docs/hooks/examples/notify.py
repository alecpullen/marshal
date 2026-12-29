#!/usr/bin/env python3
"""turn_end example: record a local notification marker without network.

The marker lives in the user's state directory, not the workspace: a turn_end
hook that writes inside the workspace makes its own proposed answer stale and
arms the verification reminder for a file the agent never changed.
"""
import json
import os
import sys


def main():
    try:
        event = json.load(sys.stdin)
    except Exception:
        return 1
    if event.get("event") != "turn_end":
        print("{}")
        return 0
    home = os.environ.get("HOME") or os.environ.get("USERPROFILE")
    if not home:
        print(json.dumps({
            "message": "No home directory is available; the notification marker was not written."
        }))
        return 0
    path = os.path.join(home, ".local", "state", "marshal", "hooks-notifications.log")
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "a", encoding="utf-8") as fh:
        fh.write("turn completed\n")
    print("{}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
