# F05 stable HTTP contract fixture

This fixture is the executable test oracle for the first verified subset of
/api/v1: profile and gear, the complete accepted public catalog manifest,
purchase request and durable operation resolution, and a confirmed own-match
result. It is OpenAPI 3.1 JSON (valid YAML input too), ready for F05-C to
publish verbatim as
`contracts/http/openapi.yaml`. It deliberately does not claim room, complete
session-return, applied-input, or movement-telemetry DTOs; their owners still
need exact contracts.

All UUIDs are strings. Currency amounts, XP, profile versions and persistent
energy are unsigned decimal strings in the exact `int64` range. Small bounded
counts are JSON integers. Positive examples include `2^53 + 1` and `MaxInt64`;
the negative examples reject numeric JSON, an out-of-range decimal, and an
unknown purchase field. `Idempotency-Key` is a required request UUID. Retrying
the same key and parameters returns the same durable resolution; reuse with
different parameters is `409 REQUEST_CONFLICT`. A stored business refusal is
an `Operation.status: refused`, while an absent owner-visible operation is
`404 OPERATION_UNKNOWN`; neither is `401 SESSION_EXPIRED`.

The request schemas reject unknown fields. Public response schemas permit
future keys except an explicit sensitive-name inventory: session/token/cookie
and password values, random seeds, hidden arena/loot values and foreign
balances are rejected at every public object boundary. Catalog conditionally
uses If-None-Match, returns ETag on both 200 and bodyless 304, and includes
location, characters, items, offers, starter profile, levels and match rewards
from the accepted F04 manifest without maps or arena internals.

Every declared route error has one exact error.code and retryable value. 429
and retryable 503 carry a required positive integer Retry-After. Applied
operations forbid a refusal reason; refused operations require one. The
2-4-player place range is a finite ordered enum, so reversed ranges cannot
validate. A canceled result has no winner, null places, zero XP and a separate
three-energy refund for each participant; finished entries have ordinary or
technical outcomes and no refund.
