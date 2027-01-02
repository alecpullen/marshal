#!/usr/bin/env python3
"""pre_tool_use example: deny writes to generated sources before dispatch."""
import json
import os
import posixpath
import re
import sys

HUNK_RE = re.compile(r"^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@")
SEARCH_RE = re.compile(r"^<{5,}\s*SEARCH\b")


def inside(root, target):
    try:
        return os.path.commonpath([root, target]) == root
    except ValueError:
        return False


def strip_diff_prefix(p):
    p = p.strip()
    if len(p) >= 2 and p[0] == '"' and p[-1] == '"':
        p = p[1:-1]
    if p.startswith("a/") or p.startswith("b/"):
        p = p[2:]
    return p


def hunk_counts(header):
    m = HUNK_RE.match(header)
    if not m:
        return 0, 0
    old = int(m.group(2)) if m.group(2) else 1
    new = int(m.group(4)) if m.group(4) else 1
    return old, new


def looks_like_unified(text):
    """Whether the proposal is a unified diff rather than SEARCH/REPLACE."""
    lines = text.replace("\r\n", "\n").split("\n")
    for i, line in enumerate(lines):
        trimmed = line.strip()
        if trimmed.startswith("File:") or SEARCH_RE.match(trimmed):
            return False
        if HUNK_RE.match(trimmed):
            return True
        if line.startswith("diff --git "):
            return True
        if (
            line.startswith("--- ")
            and i + 1 < len(lines)
            and lines[i + 1].startswith("+++ ")
        ):
            return True
    return False


def unified_paths(text):
    """Target paths from a unified diff, ignoring hunk body lines.

    A ---/+++ line inside an open hunk is content (a removed SQL/Lua comment
    turns into "--- ..."), so the hunk's declared line counts decide when a
    header pair starts the next file. Quoted headers are unwrapped the way
    Marshal's own patch parser unwraps them.
    """
    lines = text.replace("\r\n", "\n").split("\n")
    paths = []
    in_hunk = False
    old_remaining = new_remaining = 0
    for i, line in enumerate(lines):
        trimmed = line.strip()
        nxt = lines[i + 1] if i + 1 < len(lines) else ""
        if in_hunk:
            if line.startswith("\\ No newline at end of file"):
                continue
            if HUNK_RE.match(trimmed):
                old_remaining, new_remaining = hunk_counts(trimmed)
                continue
            if old_remaining <= 0 and new_remaining <= 0 and (
                line.startswith("diff --git ")
                or (line.startswith("--- ") and nxt.startswith("+++ "))
                or (line.startswith("+++ ") and HUNK_RE.match(nxt.strip()))
            ):
                in_hunk = False
            else:
                # Every hunk body line consumes its side's declared count, so
                # a later file's headers are seen once the hunk is complete.
                if line == "" or line.startswith(" "):
                    old_remaining -= 1
                    new_remaining -= 1
                elif line.startswith("-"):
                    old_remaining -= 1
                elif line.startswith("+"):
                    new_remaining -= 1
                continue
        if line.startswith("--- ") or line.startswith("+++ "):
            raw = line[4:].split("\t", 1)[0].strip()
            if raw and raw != "/dev/null":
                path = strip_diff_prefix(raw)
                if path:
                    paths.append(path)
        elif HUNK_RE.match(trimmed):
            in_hunk = True
            old_remaining, new_remaining = hunk_counts(trimmed)
    return paths


def patch_paths(text):
    """Extract target paths from a file.write_patch payload."""
    if looks_like_unified(text):
        return unified_paths(text)
    paths = []
    for line in text.replace("\r\n", "\n").split("\n"):
        trimmed = line.strip()
        if trimmed.startswith("File:"):
            path = trimmed[len("File:"):].strip()
            if path:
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


def resolve_path(root, work, rel):
    """Return (lexical_rel, real_rel) for rel, or (None, error).

    error is "outside" when the lexical path leaves the workspace and
    "symlink" when the resolved target does. An absolute path contained in
    the workspace is accepted and reduced to its workspace-relative name.
    """
    work_norm = os.path.normpath(work)
    if os.path.isabs(rel):
        lexical_abs = os.path.normpath(rel)
        if not inside(root, lexical_abs) and inside(work_norm, lexical_abs):
            lexical_abs = os.path.normpath(
                os.path.join(root, os.path.relpath(lexical_abs, work_norm))
            )
    else:
        lexical_abs = os.path.normpath(os.path.join(root, rel))
    if not inside(root, lexical_abs):
        return None, "outside"
    lexical = posixpath.normpath(
        os.path.relpath(lexical_abs, root).replace(os.sep, "/")
    )
    target = os.path.realpath(lexical_abs)
    if not inside(root, target):
        return None, "symlink"
    real_rel = posixpath.normpath(os.path.relpath(target, root).replace(os.sep, "/"))
    return (lexical, real_rel), None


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
        resolved, error = resolve_path(root, work, rel)
        if error == "outside":
            return block("Refuse a write outside the workspace.")
        if error == "symlink":
            return block("Refuse a write through a symlink outside the workspace.")
        if any(is_generated(p) for p in resolved):
            return block(
                "Generate this file from its source or edit the source template instead."
            )
    print("{}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
