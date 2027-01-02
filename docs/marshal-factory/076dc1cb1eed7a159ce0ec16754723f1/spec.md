# Settings that read plainly

**Key:** `studio-plain-settings`

## Why

Some settings rows read like faults or like code. Every secret says "Value not readable", which is how secrets are meant to work. *Network* is blank apart from a filter, and doesn't say that nothing is being recorded. *Audit* rows show "Socket · POST /api/factory/items/{id}/commands — refused:" with nothing after the colon. Search shows Mac keys on Linux.

## Decisions

- **PS1. Secrets** say "Stored", and "Just saved" for one saved on this page. A secret no credential uses says "Not used by a credential". The list's subtitle says that values can be replaced but never read back.
- **PS2. Network** says why it is empty. With the proxy off: "Nothing is recorded, because this host's network proxy is off." With it on: "No agent has reached the network yet." The filter is hidden until there is something to filter.
- **PS3. Audit** rows say where a change came from in words: "From the Studio", "From this computer", "From a connected program". A refused one says "Refused", and the reason when there is one. The route stays in the row's detail.
- **PS4. Connections** name a provider's kind in words: "OpenAI-compatible", "Ollama", "Anthropic", "ChatGPT".
- **PS5. Keys.** Search shows a shortcut only where that key works: Mac keys on a Mac, and none elsewhere except the one that opens search.

## Not covered

The names of the settings pages; the three-word filters on *Audit*; new shortcuts for Linux or Windows, where the browser keeps those keys for itself.
