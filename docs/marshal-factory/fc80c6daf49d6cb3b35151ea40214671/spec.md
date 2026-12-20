# Spec: Settle `turn_collecting_failed` uncertain steps on `reconcile`

## Observed (`e0220df1` Queue parallelism 1 & `667a59b2` Studio cron scheduler 2, 2026-12-20 11:32Z–11:37Z)
Both items finished a turn across a daemon restart, hit a report-synthesis stream drop during `turn_collecting`, and recorded `turn_collecting_failed` leaving their `implement` effect `uncertain`. Running `reconcile` returned HTTP 200 without settling the uncertain effect, and `retry` returned 409 ("the implement step is uncertain... check the item again before you retry it"), creating a circular dead-end.

## Principle
If a restart-collection failure only dropped the report synthesis read, reconciling the item must settle the uncertain effect and allow retrying the report instead of looping forever.
