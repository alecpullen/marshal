# Antigravity as an external agent

Google's Antigravity CLI (`agy`) speaks ACP v1 itself (`agy acp`), so Marshal needs no adapter. This makes it as complete as Claude Agent: conversations, factory work and threads.

## What a trial showed

29 December, `agy` 1.6.4, on a real account. The bodies are what `agy` sent.

- **Works with the engine as it is:** `initialize`, `session/new`, `session/load` in a new process, `session/cancel`, pictures, a second `session/prompt` while one runs, form questions, permission requests with `allow_once` and `reject_once`, the options `model` (category `model`) and `thought_level` (category `thought_level`), and MCP servers named in `session/new`.
- **The command is under another name.** A tool call's `rawInput` is `{"CommandLine": "touch b.txt", "WaitMsBeforeAsync": 5000, "toolSummary": "…"}`. Marshal reads `command`, so its rules judge none of them and a person is asked about every one.
- **`default` mode does not always ask.** It wrote a new file unasked, and ran `mv` because the person's own settings allow `mv`. `auto` mode ran a command outside its sandbox unasked.
- **A folder of its own with `"toolPermission": "strict"` asks before every tool,** file reads and MCP calls included, in `default` and in `accept-edits`. The folder is `--gemini-dir <dir>`. It holds the settings, the sign-in and the conversations, and none of the person's rules, skills or servers.
- **A custom agent can have no tools of its own.** With `excludeDefaultComponents: true` and no `tools`, it had only `call_mcp_tool`, `list_resources`, `read_resource` and `manage_task`. It could not write, run, read or search, also after `session/load`.
- **The instructions can be added to** with `_meta.antigravity.systemPrompt.append` in `session/new`.
- **An MCP call** is a tool call with `name: "call_mcp_tool"`, `kind: "execute"` and `rawInput: {"Arguments": {}, "ServerName": "marshal", "ToolName": "marshal_probe"}`. `ServerName` is the client's name, unless a server of the project or the person already has it: then the client's is renamed.
- **It may read a tool's description first:** a `read_file` of `<gemini dir>/antigravity-cli/mcp/<server>/<tool>.json`.
- **Usage costs nothing:** `HOME=<parent of .gemini> agy usage --output-format json`.
- **Not fenced:** servers in a project's own `.agents/mcp_config.json` start with the session, whatever the settings say. No flag tried stops it.
- **Not seen:** what a turn answers when a limit is used up.
- `gemini-helium` and `gemini-4-carbon` at `low` each fixed a small Go package, wrote tests and committed, correctly.

## Decisions

- **G1. Marshal runs it from a folder of its own,** `<data dir>/agent-accounts/antigravity/main`, never from the person's. It needs its own sign-in, once: `marshal agents login antigravity`.
- **G2. Marshal's rules decide everything.** The folder's settings are strict, written by Marshal before every start. Marshal never uses `auto`, `--dangerously-skip-permissions` or the person's saved rules.
- **G3. Only its owner starts it or sends messages on it.** Google's terms forbid sharing one account between people. This is on when the entry is added, and is for Antigravity alone. Other agents stay open to everyone.
- **G4. Its Claude models are shown, and never suggested** for factory work.
- **G5. Its two pools of quota are kept apart:** using up the one for Claude and GPT models does not stop Gemini work.
- **G6. In a thread it has only Marshal's tools.**
- **G7. A project's own Antigravity servers start with it.** Marshal says so where the agent is allowed in a project.
- **G8. Gemini CLI is left as it is.**

## Order

1. The agent, held to Marshal's rules.
2. The factory, usage and the Studio's words. Needs 1.
3. Threads. Needs 1.
