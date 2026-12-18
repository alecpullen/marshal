# Factory handoff: a worker turn the provider cut off is retried, not parked

Submit [the implementation plan](plans/2026-12-19-factory-stalled-worker-plan.md)
as one Factory draft with [the specification](feature-spec.md) in the spec field.

It has no dependencies. It does not overlap the in-flight plans it names in its
"Not alongside" line: the stale-review settlement (`8089b59c`), the Studio
recovery cause copy (`cc30b3e6`) and the report synthesis plans already own the
reviewer-checkout-head recovery and the report prompt schema. This plan owns the
other half of the stop: a worker result whose turn was cut off by its model
provider is retried, and its cause survives to synthesis.

Use the Marshal project ID and its usual repository, target branch and worker
settings. Check the effective configuration with `factory_defaults` and include any
required settings in `defaults`. Sources are read from the pushed branch by
`planSource` and `specSource`; no plan or spec text is sent inline.
