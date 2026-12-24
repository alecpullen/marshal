# Work says something about a provider only when something is wrong

## Why

The Factory health box on Work is for trouble. Since providers have limits and pools, it also appears whenever a provider
has work: "Ollama Cloud, 1 turn reserved", "Openscale.so, 1 of 6 turns reserved". A healthy factory looks as if it has a
fault, and the box takes the top of the phone's screen. The line above it, "Lanes 4 of 16, Idle slots: 26", counts things
a person has no use for.

## Decisions

- **Q1.** A provider with work, or with every place taken, adds nothing to the box. Work goes to another provider, and an
  item that has to wait says so in its own row.
- **Q2.** A provider that is paused, or whose turns wait until a known time, still has a row. It is one row: a pause and a
  wait for the same provider are not both shown.
- **Q3.** The scheduler, forge and daemon rows do not change.
- **Q4.** The line above the list says "Running". It names lanes only when all of them are busy: "All 16 lanes busy". It
  never names idle slots. The list's own headings already count the work.
- **Q5.** A provider whose configured name is a web address is shown without its ending: `openscale.so` is "Openscale".

## Not included

Which AI each item uses, the usage menu and the routing settings. Those are drawn first
(`docs/priority-routing/mockups/`) and built separately.
