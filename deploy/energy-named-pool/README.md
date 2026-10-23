# Install / rollback: energy180 + named306

This is the candidate's narrow operator package. Preparing it performs no
Docker or database action. Installation still requires CODE INSTALL on the
reviewed immutable revision and image IDs. Use an owned isolated project for
validation; never use the existing live or preview volumes for tests.

Prepare after build and independent review:

```sh
python3 deploy/energy-named-pool/prepare.py \
  --candidate-app-image sha256:REVIEWED_APP_ID \
  --candidate-bots-image sha256:REVIEWED_BOTS_ID \
  --env-file /absolute/private/operator.env \
  --project bombers-playable --output .local/energy-named-install-UNIQUE
```

Every generated entry point first verifies all four exact local image IDs.
The overrides reset inherited build instructions and use pull_policy never;
all compose run paths use --pull never and starts use --no-build/--pull never.
A missing image fails before stop, schema or activation; it cannot trigger a
build or pull from the current source tree.

The private env file provides the intended DATABASE_URL/credentials, localhost
binding, port, tokens and catalog. It is referenced, never printed or copied.
The generated descriptor pins exact candidate image IDs and exact195b rollback
images; it overrides bot pool306 for the candidate and24 for rollback. Keep
existing telemetry/DB volumes and protected previews untouched.

After CODE INSTALL only:

1. Confirm normal matches, preparation, bot assignments and pending economic
   operations have finished. Record read-only human profile/economy/history
   fingerprints and the prior slot set. Do not abort human matches to install.
2. Run generated `stop.sh` (only the specified app/bots), then `schema.sh`.
   Migration14 only adds policy60/revision0 and expands slots to306. It does
   not normalize energy or retire profiles. No schema-down is supported.
3. Run `inspect.sh`; retain its revision and slot SHA. `activate.sh REV SHA`
   refuses a live owner, active matches/preparation, reserved energy or active
   bot assignments. It atomically normalizes energy60→180, scales the fractional
   interval with integer microseconds, retires exactly the verified0/24 old
   slots and writes durable energy/retirement markers. Archive rows and FK
   history remain. A changed human nickname collision fails without writes.
4. Run `start.sh`. Admission starts only after policy/activation checks and
   manifest-only bootstrap of all306.300 startL1; the six301–306 startL4 with
   catalog-required XP once. Thereafter ordinary economy applies. Confirm all
   slots/names and initial levels, archived old slotsNULL, preservation of human
   non-energy data/history, actual health/version and ordinary Fields/Castle quick.

An unknown activation COMMIT is resolved by `inspect.sh` and exact request
retry: committed markers/revisions yield an explicit no-op. A stale revision
from before reverse cannot apply a new forward. Do not silently change the
expected revision to get past an error. If provisioning stops partway, repeat
candidate startup; existing slots retain their state. **Do not start195b until
full306 and mapping1–24 have been checked**, or its legacy fallback could
reclaim an archived old bot in a missing early slot.

Emergency rollback after full306: stop app/bots while idle, inspect, then run
`rollback-195b.sh CURRENT_REVISION`. The candidate helper first requires exact
full306 mapping and converts energy180→60 on the current DB. Only then are the
exact195b images started with pool24. Slots25–306 and new progress remain in
storage; archived old profiles are not restored. **Castle bots are unavailable
in this temporary rollback** because the sixL4 are slots301–306. Never use the
older420/schema13 rollback wrapper, migration-down, or restore an old dump.

Return forward: stop while idle, inspect and run `forward.sh CURRENT_REVISION`.
The helper converts60→180 without a second retire; manifest bootstrap reuses all
306 with current progression. Existing created profiles never get starter again.

The source-stage checks alone are insufficient to claim this package installed
or verified. Actual isolated PG/unknown-retry/reverse/forward and exact image
startup evidence, independent xhigh review and final development gate must be
attached to the final revision before CODE INSTALL.
