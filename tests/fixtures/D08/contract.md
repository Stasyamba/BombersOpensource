# D08-T progression contract

`progression.XPForOutcome` receives a finalized result fact. Ordinary place
ranges use the payout for `To`; technical defeat, voluntary leave, unrecoverable
game failure, and simultaneous final defeat use the explicit zero values in the
accepted F04 table. It does not select an elimination-cause precedence.

`progression.ApplyXP` receives the stored `(experience, level)`, a caller-owned
non-negative `AwardedXP`, and an immutable catalog level table. It adds XP even
after level 10, retains a stored level when a later catalog changes, and returns
each crossed level 2 through 10 once with its gold and minimum-energy award.

The D08 storage boundary is constructed with its accepted D06 store and called
only inside D03's live `pgx.Tx` with its `EffectContext`. Its `Applied`
calculation equals the caller-supplied calculation; the D03 adapter creates
the version write, receipt envelope and outbox after `Apply` returns. It stages `profiles.experience/level`, one `level_awards` row
per newly reached level (the D01 primary key is `(profile_id, level)`), one
aggregate gold `wallet_entries` row per `(operation_id, profile_id, currency)`,
and one D06 `LevelMinimumAction` for every newly awarded level batch. D03 owns
the operation row, profile version, outbox, retries, COMMIT outcome resolution,
and rollback. The future D11 result owner supplies the match outcome and owns
the match lifecycle.
