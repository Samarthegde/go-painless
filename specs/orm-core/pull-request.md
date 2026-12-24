# orm-core: a Django-style ORM and migrations for Go

go-painless is for Django class-based-view developers moving to Go. Go's database libraries
(GORM, sqlc, database/sql) don't work like Django's ORM. Field options live in library-specific
tags, table names follow other conventions, there's no `makemigrations`, and GORM in particular
needs extra fields and tags that a Django-style model can't express (checked in GORM's source:
it reads only the `gorm` tag, needs an explicit `CategoryID` field for belongs-to, and its naming
hook only sees the struct name). The planned DRF-style API layer (spec drf-core) needs a model
layer that thinks like Django. This spec builds it. drf-core will be built on top afterwards.

**Kind:** MVP · **Delivery:** In phases

## What changed

- `.gitignore`
- `AGENTS.md`
- `CLAUDE.md`
- `README.md`
- `app.go`
- `app_test.go`
- `atomic.go`
- `atomic_test.go`
- `db.go`
- `db_test.go`
- `doc.go`
- `docs/adr/0001-own-orm-on-pgx-postgres-only.md`
- `docs/adr/0002-models-as-structs-with-one-painless-tag.md`
- `docs/adr/0003-django-style-go-migration-files.md`
- `docs/adr/0004-string-lookups-checked-at-query-time.md`
- `errors.go`
- `errors_test.go`
- `example_test.go`
- `examples/shop/catalog/migrations/0001_initial.go`
- `examples/shop/catalog/migrations/doc.go`
- `examples/shop/catalog/models.go`
- `examples/shop/cmd/demo/main.go`
- `examples/shop/cmd/manage/main.go`
- `examples/shop/shop_test.go`
- `go.mod`
- `go.sum`
- `internal/pgtest/pgtest.go`
- `internal/pgtest/pgtest_test.go`
- `lookups.go`
- `lookups_test.go`
- `manage.go`
- `manage_test.go`
- `migrate/autodetector.go`
- `migrate/autodetector_test.go`
- `migrate/e2e_test.go`
- `migrate/executor.go`
- `migrate/executor_test.go`
- `migrate/graph.go`
- `migrate/graph_test.go`
- `migrate/migration.go`
- `migrate/operations.go`
- `migrate/operations_test.go`
- `migrate/questioner.go`
- `migrate/questioner_test.go`
- `migrate/recorder.go`
- `migrate/recorder_test.go`
- `migrate/registry.go`
- `migrate/sql.go`
- `migrate/sql_test.go`
- `migrate/state.go`
- `migrate/state_test.go`
- `migrate/testdata/e2e/blog_models.go.txt`
- `migrate/testdata/e2e/expected/0001_initial.go.txt`
- `migrate/testdata/e2e/expected/0002_auto.go.txt`
- `migrate/testdata/e2e/expected/0003_auto.go.txt`
- `migrate/testdata/e2e/manage.go.txt`
- `migrate/testdata/e2e/models_v1.go.txt`
- `migrate/testdata/e2e/models_v2.go.txt`
- `migrate/testdata/e2e/models_v3.go.txt`
- `migrate/writer.go`
- `migrate/writer_test.go`
- `model.go`
- `prefetch.go`
- `prefetch_test.go`
- `queryset.go`
- `queryset_test.go`
- `raw.go`
- `raw_test.go`
- `relations.go`
- `relations_test.go`
- `save.go`
- `save_test.go`
- `scan.go`
- `schema/checks.go`
- `schema/checks_test.go`
- `schema/model.go`
- `schema/model_test.go`
- `schema/naming.go`
- `schema/naming_test.go`
- `schema/registry.go`
- `schema/tags.go`
- `schema/tags_test.go`
- `schema/types.go`
- `selectrelated.go`
- `selectrelated_test.go`
- `sqlbuild.go`
- `sqlbuild_test.go`
- `testmodels_test.go`

## Decisions

- **D1: What does go-painless build on for the database?** Its own ORM on pgx, Postgres only, replacing GORM. Gives up: GORM's maturity and ecosystem. We own SQL generation, NULL handling, type scanning and injection safety. Users can't use GORM plugins.
- **D2: How are models declared?** Go structs embedding `painless.Model`, one `painless` tag per field with Django option names, pointer means nullable, `ForeignKey[T]` and `ManyToMany[T]` types, and an optional `Meta()` method. Explicit app labels via `painless.App("catalog", ...)`. Gives up: Tag typos are found at startup (by the checks), not at compile time. Relation fields are wrapper types (`.ID`, `.Get()`), not plain structs. Tag defaults are filled in by `New[T]()`, not by struct literals, since Go can't tell an unset field from a zero one.
- **D3: How do schema changes reach the database?** Django-style migration files as generated Go operations, applied by `migrate` through a user-owned `manage.go`, recorded in `painless_migrations`, rolled back by reversing operations. Gives up: Roughly double the work of add-only auto-sync. Migration files must compile. The first migration of each app needs one import line in `manage.go`. Data migrations use today's model structs, not historical ones as in Django, so old `RunGo` code can break if models change (the README warns: use `RunSQL` or raw SQL in data migrations).
- **D4: How are queries written?** Django-style string lookups (`Filter("price__gte", 10)`), checked against the model when the query runs, always parameterised. Immutable chaining. Errors are returned by terminal methods (`All`, `Get`, `Count`, ...). Gives up: Typos are runtime errors, not compile errors.
- **D5: How do related objects load?** Explicit: `.ID` always, `.Fetch(ctx, db)` for one object, `SelectRelated` (JOINs, forward foreign keys including chains) and `PrefetchRelated` (many-to-many, one extra query per relation). Gives up: `product.Category.Name` doesn't work unless loaded. `.Get()` reports whether it was loaded. No reverse relations yet.
- **D6: How do tests get a Postgres?** A throwaway `postgres` container started with the `docker` command, or `PAINLESS_TEST_POSTGRES` if set. Each test package gets a fresh database. Database tests skip with a message if neither is available. Gives up: Running the full test suite needs Docker or a URL.

## How it was checked

| Criterion | Checked by | Result |
|---|---|---|
| AC1: Models using every field type and tag option map to the documented columns, names and constraints. Default table names match Django's rule. | Automated | `TestCatalogMatchesModels` (migrate/sql_test.go) reads pg_attribute, pg_constraint and pg_indexes: `catalog_product` columns (varchar(200) unique title, text body, nullable note, `in_stock boolean NOT NULL DEFAULT true` with an index), `category_id` FK `ON DELETE RESTRICT`, `catalog_product_tags` unique pair with cascading FKs, `(category_id, created_at DESC)` index, unique_together, `custom_shelves` (Meta.Table), `legacy_code` (db_column), quoted `order`/`user`, self-referencing `parent_id`; `TestNamesStayWithinLimit` and `TestConstraintNameTooLongIsTruncatedWithAHashAndStaysUnique` cover 63-character names; `TestTableNames` covers `catalog_orderitem`. All pass. |
| AC2: Startup checks report every listed model mistake at once, each naming `app.Model.field`. | Automated | `TestEveryProblemAcrossModelsIsReportedAtOnce` reports all 5 problems across two models as `catalog.Model.field: ...`; one test per listed check in schema/checks_test.go, plus `TestValidModelsHaveNoProblems` and `TestTheSameModelInTwoAppsIsADuplicateTable`. All pass. |
| AC3: `makemigrations` writes a gofmt-clean Go migration that compiles, for each kind of change the autodetector covers. Running it again with no model change says "No changes detected". With `--check`, it exits 1 when changes are pending. | Automated | `TestEndToEnd` builds a temporary module, runs makemigrations through its manage.go for 3 model versions, compares each file to hand-written expected files, checks gofmt and `go vet`/build, `No changes detected`, `--check` exit 1/0, `--dry-run`, `--name x` → `0003_x.go`, package creation with the import line, a hand-edited RunSQL, and that the migrated schema equals one made fresh; `TestEachKindOfChange` covers every change kind; `TestCrossAppForeignKeyDependsOnLatestMigration`. All pass. |
| AC4: The autodetector asks about renames and one-off defaults as described, and `--noinput` behaves as described. | Automated | `TestEndToEnd` answers "y" (RenameField, data kept), "n" (remove + add), a `0` one-off default filling existing rows, and `--noinput` refusing naming `catalog.Product.title`; `TestModelRename`, `TestFieldRenameCandidatesAskedOneAtATime`. All pass. |
| AC5: `migrate` applies migrations in dependency order across apps, records them, and rolls back to any target or `zero`. Irreversible operations stop a rollback with a clear error. A failing migration leaves the database and `painless_migrations` unchanged. Concurrent `migrate` runs don't both apply. Two leaf migrations in one app are reported as a conflict. | Automated | `TestEndToEnd` (dependency order across blog/catalog, `painless_migrations` records, `migrate catalog 0001` restores the snapshot, `zero` drops catalog tables, `--plan`, `No migrations to apply.`, unknown target, conflicting `0003_x, 0003_y`); `TestIrreversibleRollbackChangesNothing` (`Operation RunSQL in catalog.0004_x is not reversible`), `TestFailingMigrationIsNotRecorded`, `TestConcurrentMigrateRunsOnce`, `TestRunGoRunsInsideTheTransaction`. All pass. |
| AC6: `showmigrations` and `sqlmigrate` (forwards and backwards) print the expected output. | Automated | `TestEndToEnd` checks `showmigrations` `[X]`/`[ ]` output and runs `sqlmigrate` output (forwards and `--backwards`) by hand to reach the same schema as migrate; unknown migration error; `TestSqlmigrate` shows RunGo as a comment. All pass. |
| AC7: QuerySets support every listed lookup, `Exclude`, ordering (including `Meta` ordering), limit/offset, `All`, `First`, `Get` (with both errors), `Count`, `Exists`, bulk `Update` and `Delete`. Unknown field names give the documented error. | Automated | `TestEveryLookup` (every lookup, `icontains "50%"`, empty `in`, `isnull` on a column and an FK, inclusive `range`), `TestExcludeInvertsAndKeepsNulls`, `TestOrdering`, `TestGetAndFirst`, `TestCountAndExists`, `TestBulkUpdateAndDelete`, `TestReusingABaseQuerySet`, `TestInjectionAttemptIsData`, `TestLookupErrors` (sorted choices, unsupported lookup, wrong value type). All pass. |
| AC8: `New` fills tag defaults. `Save` inserts and updates, applying `auto_now`/`auto_now_add`. `Delete` removes. Unique violations return `IntegrityError` naming the field. `Atomic` commits, rolls back on error, and nests with savepoints. | Automated | `TestNewFillsDefaults`, `TestSaveInsertsAndUpdates` (ID, timestamps in UTC, only updated_at changes), `TestSaveStoresFieldsAsTheyAre`, `TestDelete` (Save of a deleted object → ErrDoesNotExist), `TestSaveIntegrityErrors`/`TestUniqueTogetherViolationNamesBothFields`, `TestAtomicCommitsAndRollsBack`, `TestNestedAtomicUsesASavepoint`, `TestAtomicRollsBackOnPanic`. All pass. |
| AC9: `ForeignKey` and `ManyToMany` work as described, including `SelectRelated` chains, `PrefetchRelated` in one extra query, every `on_delete` mode, and `ErrProtected`. | Automated | `TestForeignKeyGetAndFetch` (not loaded, Fetch in 1 query), `TestSelectRelatedChainInOneQuery` (1 query, counted with a pgx tracer), `TestSelectRelatedOnANullKey`, `TestPrefetchRelatedTwentyProductsInTwoQueries`, `TestManyToMany` (Set/Add/Remove), `TestManyToManyWithMissingIDChangesNothing`, `TestDeletingATagRemovesItsLinks`, `TestEveryOnDeleteMode` (protect → ErrProtected, cascade, set_null). All pass. |
| AC10: `Raw` maps rows into model structs. | Automated | `TestRaw` (mapping by column name, a parameter, unselected columns stay zero, empty result is a non-nil empty slice), `TestRawErrors` (unknown column named). All pass. |
| AC11: The `examples/shop` app (models, `manage.go`, migrations, a small program using QuerySets) works when following the README from scratch. The README includes a Django → go-painless mapping table. `AGENTS.md` and a one-line `CLAUDE.md` exist. | You, confirmed | automated part passes: `TestShop` builds the example, migrates and runs the demo against test Postgres; `go run ./examples/shop/cmd/manage makemigrations --check` prints `No changes detected` and exits 0. The user followed the README quick start from scratch in a new folder and confirmed it works (`checked AC11`, 2026-12-24), and confirmed it again after the review fixes and the D1 re-acceptance (`checked AC11`, 2026-12-24). |

- Quality command: `go vet ./... && test -z "$(gofmt -l .)"` passed.
- Test command: `go test ./...` passed.

## Review

Verdict: Ready, on 2026-12-24 17:05. Full report: `specs/orm-core/review.md`.

## New dependencies

- github.com/jackc/pgpassfile (in go.mod)
- github.com/jackc/pgservicefile (in go.mod)
- github.com/jackc/pgx/v5 (in go.mod)
- github.com/jackc/puddle/v2 (in go.mod)
- golang.org/x/sync (in go.mod)
- golang.org/x/text (in go.mod)

## Decision records

- D1: docs/adr/0001-own-orm-on-pgx-postgres-only.md
- D2: docs/adr/0002-models-as-structs-with-one-painless-tag.md
- D3: docs/adr/0003-django-style-go-migration-files.md
- D4: docs/adr/0004-string-lookups-checked-at-query-time.md

## Ownership

The developer explained the code in their own words (2 answers, in `specs/orm-core/tasks.md`).

- Where to start reading: README.md (quick start and the Django → go-painless table), then `examples/shop`. In the code: `queryset.go` → `sqlbuild.go`/`lookups.go` → `scan.go` for queries; `manage.go` → `migrate/autodetector.go` → `migrate/writer.go` for makemigrations; `migrate/executor.go` for migrate; `schema/` for how a struct becomes a model.
- How to tell it is broken: `go test ./...` (needs Docker or `PAINLESS_TEST_POSTGRES`; database tests skip, not fail, without either, so check for SKIP lines). `go run ./examples/shop/cmd/manage makemigrations --check` exits 1 if the example's migrations are stale. At runtime, startup checks list every model mistake as `app.Model.field: ...`.
- How to turn it off or undo it: this is the library itself, so there is no switch. In a user's project, `go run ./cmd/manage migrate <app> zero` rolls an app's tables back, and `sqlmigrate <app> <migration> --backwards` shows the SQL first. A migration that fails leaves no trace, since each one runs in a single transaction with its record.

---
Planned and checked with Blueprint. Spec: `specs/orm-core/`
