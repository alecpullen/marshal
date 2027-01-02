# Library: your connected programs first

**Key:** `studio-marshal-clients`

## Why

The *MCP* tab lists every program that may use Marshal. Marshal also registers one for each of its own running agents, named "Marshal session sess_1798015767475935131". Dozens of them bury the three a person added. Most belong to agents that ended long ago: a daemon restart or twelve hours ends their access, and the record stays until somebody presents the dead token.

## Decisions

- **MC1. Yours first.** The list shows the programs a person registered.
- **MC2. Marshal's own are one line.** Below them, a closed line says "Marshal's own agents" with the count. Opening it lists them. With none, there is no line.
- **MC3. No internal IDs.** Such a row is called *Marshal agent*, with when it connected. Its page offers no grants and no *Delete*, because Marshal manages it.
- **MC4. Dead records go.** The daemon removes its own records that can no longer be used: all of them when it starts, and expired ones whenever it issues a new one. Programs a person registered are never touched.
- **MC5. Words.** "1 repository", "2 repositories", "Every repository".

## Not covered

The tab's name; when a program was last used; a program's grants.
