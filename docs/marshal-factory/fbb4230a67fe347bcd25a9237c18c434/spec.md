# Two automated reviews at a time

## What went wrong

Open Code Review (OCR) reads a change before the factory's reviewer does and hands it evidence. One host runs one OCR review at a time. Another waits 20 minutes for its turn and is then skipped with the reason `busy`, and the reviewer works without its evidence.

With several items under review at once, one run often outlasts that wait. By 29 December at least 11 recent reviews had got no OCR evidence this way, after up to 20 minutes of waiting each. #897's last review is one of them: its reviewer noted "OCR evidence was unavailable (busy)".

## What changes

- **D1.** A host runs up to two OCR reviews at once.
- **D2.** A third waits as today: up to 20 minutes, in no fixed order, and skipped as `busy` after that.
- **D3.** The slots stay locks held by the operating system, so a killed agent still frees its own.

## What stays

- A run's own token budget, concurrency and time limit.
- The bridge's deadline, which covers the wait and the longest run.
- No setting, contract field or screen.

## Cost

Reviews that were skipped now run, so the provider behind the OCR profile does up to twice as much OCR work at busy times. Two is chosen over three for that reason.

## Not covered

Runs that spend their token budget before they reach every file. That needs its own look at which files OCR reads first.
