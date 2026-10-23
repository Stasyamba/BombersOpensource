# Database migrations

The PostgreSQL schema is versioned with Goose in `migrations/`. It deliberately
contains no player or catalog seed data: profile creation and catalog
publication are application transactions.

From `server/`, provide the connection string through the environment and run:

```sh
GOOSE_DBSTRING="$DATABASE_URL" goose -dir db/migrations postgres up
```

The first migration establishes catalog and profile storage. The second adds
operations, session ownership, match storage, energy accounting, journals, and
the outbox. Re-running `up` is safe; do not put a DSN on the command line.
