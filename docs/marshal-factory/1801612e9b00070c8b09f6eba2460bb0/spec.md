Bug report, 17 December 2026 (operator, strix): after each drain restart, every item whose worker was mid-turn went to needs_input with "factory effect outcome uncertain: context canceled" while the worker kept running, and none settled when its turn ended, even after a reconcile. The shutdown marks those steps uncertain, and the next image's collector only completes a dispatched step, so the collected outcome is discarded.

From docs/daemon/fast-restart.md, R2 decision 6: a step whose turn survived a restart is collected from that turn; at shutdown the collection is cancelled and the effect stays dispatched, so the next boot collects it again.

Expected: a worker's turn that survives a restart completes its step when it ends, with no person's decision.