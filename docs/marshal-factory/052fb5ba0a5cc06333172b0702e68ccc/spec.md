# A conversation keeps its Ask or Act setting

## The problem

A person sets a conversation to Ask. The daemon restarts, or a new build replaces the
project's child, and the conversation comes back in the configured default, which is Act.
Nothing says so. The agent may then edit files and run commands that the person had ruled
out for that conversation.

The original design chose this (`docs/interaction-modes/feature-spec.md`, *Starting
defaults and lifetime*): a resumed conversation used the configured defaults. It was
written when a person resumed a conversation by hand. A daemon now reopens conversations
by itself, so a restart undoes a choice nobody touched. A factory reviewer has the same
fault: it starts in Ask with leave to run checks, and a restored one comes back in Act.

## Decisions

- **K1.** The mode a conversation was last set to, Ask or Act, is stored with the
  conversation and restored whenever it is opened again: after a restart, on a resume and
  on a reattach. This covers every way of setting it: the Studio, the TUI, a command, and
  the mode a session was started with.
- **K2.** A conversation whose mode was never set opens in the configured default, as now.
- **K3.** A restore never adds Auto. Auto comes back only when it was on in the
  conversation and the configured default has it on too.
- **K4.** System access is never stored and never restored.
- **K5.** Ask's leave to run build and test commands (`verify`) belongs to the Ask it was
  given with. It is stored and restored with Ask, and never with Act.
- **K6.** Act that was granted by approving one request is a grant, not a setting. It is
  not stored.
- **K7.** A change of the configured mode while the conversation is open replaces the
  conversation's setting, as now, and the stored setting is forgotten with it.
- **K8.** A setting that cannot be saved does not refuse the change; it is logged. One
  that cannot be read back opens the conversation in Ask, the narrower mode, and is logged.

## Not in scope

A notice in the transcript, a new control, and any change to what Ask and Act allow.
