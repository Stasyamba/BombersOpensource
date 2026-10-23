# D01-T: PostgreSQL schema contract

This fixture fixes the public D01 migration contract before D01-C.  It is not
production DDL and does not seed player data.

## Migration interface

- Production migrations live only in `server/db/migrations/` and have Goose
  versioned `*.sql` filenames. D01-C must publish at least two logical stages:
  catalog/profile foundation followed by game-storage tables and constraints.
  This makes the previous-version upgrade non-vacuous; it is migration
  organisation, not a new game rule. An empty directory is never a successful
  D01 run.
- The public application command is run from `server/`:

  ```sh
  GOOSE_DBSTRING="$TEST_DATABASE_URL" \
    /private/tmp/bombers-main-20260909/tools/bin/goose \
    -dir db/migrations postgres up
  ```

  The DSN is an environment value only.  It must not be placed on a command
  line or recorded in logs.  `goose -dir db/migrations postgres up` may be
  repeated without changing the final schema.
- D01 integration tests read `TEST_DATABASE_URL` from their process
  environment.  Each leaf creates and drops only its own temporary PostgreSQL
  database.  The test's migration directory is the future production
  directory above; no empty fixture directory can make a zero-migration run
  pass.

## Names, types, and behavior exercised by the tests

The executable tests require every PostgreSQL name, type, and nullability from
technical design section 9: `catalog_entities(code text, kind text)`,
`content_releases(id text, manifest jsonb, sha256 bytea, created_at timestamptz)`,
`profiles(id uuid, nickname_display text, nickname_key text,
selected_character_code text, experience bigint, level smallint, version bigint,
created_at timestamptz, updated_at timestamptz)`,
`profile_characters(profile_id uuid, character_code text,
acquired_operation_id uuid, acquired_at timestamptz)`,
`profile_items(profile_id uuid, item_code text, owned_uses integer)`,
`wallets(profile_id uuid, currency text, balance bigint)`,
`level_awards(profile_id uuid, level smallint, operation_id uuid,
awarded_at timestamptz)`,
`profile_energy(profile_id uuid, units bigint, reserved_units integer,
regen_anchor_at timestamptz NULL)`, `energy_entries(operation_id uuid,
profile_id uuid, units_delta bigint, reserved_delta integer, units_after bigint,
reserved_after integer, reason text, created_at timestamptz)`,
`runtime_control(id smallint, generation bigint, instance_id uuid,
started_at timestamptz, state text)`, `sessions(id uuid, profile_id uuid,
token_hash bytea, owner_generation bigint, created_at timestamptz,
ended_at timestamptz NULL, end_reason text NULL)`, `matches(id uuid, room_id uuid,
owner_generation bigint, content_release_id text, map_code text NULL, random_seed bytea,
state text, started_at timestamptz NULL, ended_at timestamptz NULL, finish_reason text NULL,
terminal_operation_id uuid NULL)`, `match_participants(match_id uuid, profile_id uuid,
slot smallint NULL, state text, ready_revision integer, character_code text NULL,
loadout_snapshot jsonb NULL, entry_energy smallint, eliminated_at_ms bigint NULL,
elimination_group integer NULL, death_reason text NULL, outcome text NULL, place_from smallint NULL,
place_to smallint NULL, awarded_xp bigint)`, `energy_reservations(id uuid, match_id uuid,
profile_id uuid, ready_revision integer, units smallint, state text,
created_at timestamptz, closed_at timestamptz NULL)`, `loot_claims(match_id uuid,
entity_id bigint, profile_id uuid, kind text, amount bigint, operation_id uuid,
claimed_at_ms bigint)`, and `operations(id uuid,
operation_key text, kind text, request_profile_id uuid, request_hash bytea,
result jsonb, created_at timestamptz)`, `wallet_entries(operation_id uuid,
profile_id uuid, currency text, delta bigint, balance_after bigint, reason text,
created_at timestamptz)`, and `outbox_events(id uuid, operation_id uuid,
profile_id uuid, profile_version bigint, type text, payload jsonb,
created_at timestamptz, delivered_at timestamptz NULL, attempts integer)`.

`profiles(id, selected_character_code)` must have a composite foreign key to
`profile_characters(profile_id, character_code)` that is `DEFERRABLE INITIALLY
DEFERRED`.  A selected character must also be a catalog code.  The tests prove
the deferred behavior by inserting a profile before its free ownership in one
transaction, then prove that rollback leaves neither row.

The suite reads PostgreSQL catalogs for every primary, unique, and foreign key
of these tables, without fixing constraint names. It then writes isolated
invalid rows for catalog/profile/wallet/level, energy, runtime/session,
match/participant/loot, reservation, operation, journal, and outbox groups.
Checks cover negative values, stated text states, currency and level ranges,
composite foreign keys, and the required partial uniqueness rules. Both sides
of the session end fields, reservation closure, and energy regeneration-anchor
iff constraints are exercised by real SQL.

`nickname_key` must use the accepted binary comparison. The suite proves this
without naming the unique index by committing two otherwise valid owned
profiles whose keys differ only by ASCII case. Both must persist. The catalog
foreign keys from `profiles.selected_character_code`,
`profile_characters.character_code`, `profile_items.item_code`,
`matches.map_code`, and `match_participants.character_code` must reject
deletion of a referenced code (`NO ACTION` or `RESTRICT`, never cascade).
Representative character, item, and map deletes must return SQLSTATE `23503`.

The accepted match state matrix is also executable: only
`preparing/running/finished/canceled` are accepted; `running` and `finished`
need map and start time, while both terminal states need end time. Each test
row otherwise satisfies the accepted fields, so another failed constraint
cannot mask the intended boundary.
Unique constraints/indexes reject a second active session for a profile, a
second active energy reservation for a profile, a duplicate
`(match_id, profile_id, ready_revision)` reservation, and a duplicate
`operations.operation_key`.  The suite also requires the section 9.6/9.7
lookup indexes by their table columns and partial predicates, without imposing
arbitrary SQL constraint or index names.

Profile creation, purchases, energy accounting, and runtime recovery business
logic are outside D01.  This contract only establishes the storage constraints
those components rely on.
