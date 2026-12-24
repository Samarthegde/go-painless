# 3. Change schemas through Django-style migration files written in Go

- **Status:** Accepted
- **Date:** 2026-12-24
- **Spec:** [specs/orm-core/requirements.md](../../specs/orm-core/requirements.md), decision D3
- **Replaces:** Nothing

## Context

Model changes have to reach the database safely, with history and rollback. Django developers
know `makemigrations` and `migrate`: reviewable files, applied in dependency order, recorded
in a table, reversible. Once users have migration histories, the file format is hard to
change.

## Decision

`makemigrations` compares the models with the state rebuilt by replaying the existing
migrations, as Django does, so there is no snapshot file. It writes the next file, such as
`catalog/migrations/0002_product_note.go`. The file is generated Go code that calls
`migrate.Register` with operations such as `CreateModel`, `AddField`, `RenameField`, `RunSQL`
and `RunGo`.

The files are compiled into the user's `cmd/manage` program, which calls `painless.Manage`.
`migrate`, `showmigrations` and `sqlmigrate` work like Django's commands:

- **Lock:** `migrate` takes a Postgres advisory lock.
- **Transactions:** it runs each migration and its record in `painless_migrations` in one
  transaction.
- **Rollback:** it rolls back by reversing operations.

Go files allow data migrations (`RunGo`), and replaying operations needs no snapshot to keep
in step.

## Consequences

- **We gain:** The workflow Django developers know, reviewable and editable migrations, data
  migrations in Go, and deploys that need only the compiled binary.
- **We give up:**
  - Roughly double the work of an add-only auto-sync.
  - Migration files must compile.
  - Each new app needs one blank import line in `manage.go`.
  - `RunGo` uses today's model structs, not historical ones as Django does, so old data
    migrations can break when models change. The README recommends `RunSQL` for data
    migrations.
  - The format may still change before v1.
- **Revisit when:** Teams need plain SQL migration files for DBAs or other tools. `sqlmigrate`
  prints the SQL, but the files stay Go.

## Alternatives

- **Add-only auto-sync at startup:** no history, no rollback, and no review before a column is
  dropped.
- **SQL up/down files plus a schema snapshot:** no Go data migrations, and the snapshot can
  drift from the files.
