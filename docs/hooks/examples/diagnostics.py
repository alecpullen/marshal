#!/usr/bin/env python3
"""post_tool_use_failure example: concise diagnostic feedback on a failure."""
import json
import sys


def main():
    try:
        event = json.load(sys.stdin)
    except Exception:
        return 1
    if event.get("event") != "post_tool_use_failure":
        print("{}")
        return 0
    result = event.get("result") or {}
    tool = event.get("tool_name") or "tool"
    err = str(result.get("error") or "failed").strip().splitlines()
    first = err[0][:200] if err else "failed"
    msg = tool + " failed"
    code = result.get("exit_code")
    if isinstance(code, int):
        msg += " (exit %d)" % code
    if first:
        msg += ": " + first
    print(json.dumps({"message": msg}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
