# Threads: what the first real thread showed

The first real thread (2026-12-24) found the cause of a bug in five minutes and asked good questions. Using it showed
problems on the page and behind it. This spec fixes both. The bug that thread is about, cloning with a saved token, is
planned by the thread itself and is not part of this.

## The page

- **F1. Offered answers can be chosen.** A question's options are drawn as rows a person taps, each with its label and
  its description in full. "Something else" opens a field for the person's own words. A question that takes several
  answers lets several rows be chosen. One question and several look the same. A lone question that takes one
  answer is sent by the tap that chooses it. Anything else is sent by Answer. The Overview keeps its buttons, for want
  of room.
- **F2. Each question is written once.** The card over several questions is titled "2 questions", with no body, and
  the questions follow it.
- **F3. A thread waiting for an answer shows what it found.** While a request waits, the turn has not ended: its last
  step is shown with its text open, and "Ended without an answer" is not said.
- **F4. A thread that cannot be opened says so,** with the reason and Try again, in place of an empty page.

## Behind the page

- **F5. The conversation's own model slot is used.** A thread runs on `[models] thread`, and the always-on Marshal
  conversation on `[models] marshal`, with the fallbacks the router already has. A model a person picks still wins.
- **F6. File search takes the patterns agents write.** `include` accepts `**`, a folder, and the plain globs it accepts
  today. When nothing matches and no file matched the pattern, the answer says the pattern is the reason.
- **F7. A thread takes its generated title while it waits,** not only when its turn ends.
- **F8. A thread reads current code.** When a project has a registered repository, the thread reads a clean copy of the
  branch the factory builds from, fetched when the thread's agent starts. The person's own folder is never changed.
  Without a repository, or when no copy can be made, it reads the project's folder as today, and the thread still
  starts. A thread run by an outside agent keeps reading the project's folder, because the person's permission for that
  agent names the folder.
