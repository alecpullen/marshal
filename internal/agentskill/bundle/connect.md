# Connecting to the factory

The factory is reached through Marshal's MCP server. It runs as a local command, so nothing listens on the network.

## On the machine that runs Marshal

Ask the person to run one of these inside the project, in their own terminal. It shows what it will change and asks
before it changes anything:

```
marshal mcp setup claude-code
marshal mcp setup antigravity
```

Then the agent must be restarted, or its MCP servers reloaded, before the tools appear. Running the command again
updates this skill and adds the project you are in.

## From another machine

Setup is by hand:

1. In the Studio, under Settings, Access, the person creates an MCP client and gives it this project: read, create
   drafts and edit drafts. The credential is shown once.
2. On the Marshal machine they save it to a file only they can read (mode 0600).
3. They register an MCP server named `marshal` whose command is `ssh`, with the arguments
   `<host> marshal mcp --credential-file <path on that host>`.

## When it does not work

- **The tools are missing:** the agent has not loaded the server. Check its MCP list, then restart it.
- **"must be 0600":** the credential file can be read by others. The person fixes its mode.
- **The daemon does not answer:** `marshal daemon status` says why.
- **`factory_projects` is empty, or the project is not listed:** the client has no access to it. The person runs the
  setup command inside the project, or adds it in the Studio.

Never ask the person to paste a credential into the conversation, and never print one.
