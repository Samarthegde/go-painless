# Tasks

Status: Done

## Tasks

### Phase 1: Models are declared Django-style, startup checks report mistakes, and the database connects

- [x] T1: Module skeleton and Postgres test harness (Docker CLI, or `PAINLESS_TEST_POSTGRES`; fresh database per test package; skip with a message when neither is available) (AC1, AC5, AC7, AC8, AC9)
  - Files: go.mod, go.sum, .gitignore, doc.go, internal/pgtest/pgtest.go, internal/pgtest/pgtest_test.go
- [x] T2: `schema` package: `painless` tag parsing, field types → column types, Django naming (snake_case columns, `app_model` tables, 63-character identifiers), `Meta`, app registry, startup checks listing every problem; `painless.Model`, `ForeignKey[T]`, `ManyToMany[T]` types, `painless.App` and `painless.Setup` (AC1, AC2)
  - Files: schema/tags.go, schema/types.go, schema/naming.go, schema/model.go, schema/registry.go, schema/checks.go, schema/tags_test.go, schema/naming_test.go, schema/model_test.go, schema/checks_test.go, model.go, app.go, app_test.go
- [x] T3: Database connection: `painless.Connect` (pgx pool), the `DB` interface shared by pool and transactions, error values (`ErrDoesNotExist`, `ErrMultipleObjectsReturned`, `ErrProtected`, `IntegrityError`) and pgx error-code mapping (AC8, AC9)
  - Files: db.go, errors.go, db_test.go, errors_test.go, go.mod, go.sum

### Phase 2: makemigrations writes Go migration files and migrate applies and rolls them back through manage.go

- [x] T4: Migration operations and state replay: `Migration`, `Dep`, `Register`, the dependency graph with conflict detection, every operation's state change and forward/backward Postgres SQL (AC1, AC5)
  - Files: migrate/migration.go, migrate/registry.go, migrate/graph.go, migrate/state.go, migrate/operations.go, migrate/sql.go, migrate/graph_test.go, migrate/state_test.go, migrate/operations_test.go, migrate/sql_test.go
- [x] T5: Executor: advisory lock, one transaction per migration, the `painless_migrations` recorder, forward and backward plans to any target or `zero`, irreversible-operation errors, `RunGo` inside the transaction (AC5)
  - Files: migrate/executor.go, migrate/recorder.go, migrate/executor_test.go, migrate/recorder_test.go
- [x] T6: Autodetector, questioner and writer: diff models against replayed state, rename and one-off-default prompts, `--noinput` behaviour, gofmt-clean Go migration files with automatic names (AC3, AC4)
  - Files: migrate/autodetector.go, migrate/questioner.go, migrate/writer.go, migrate/autodetector_test.go, migrate/questioner_test.go, migrate/writer_test.go, migrate/state.go, migrate/state_test.go
- [x] T7: `painless.Manage` with `makemigrations`, `migrate`, `showmigrations`, `sqlmigrate` and their flags, plus end-to-end tests that build a temporary project, generate migrations through its manage.go, compile them, and migrate (AC1, AC3, AC4, AC5, AC6)
  - Files: manage.go, manage_test.go, migrate/e2e_test.go, migrate/testdata/e2e/models_v1.go.txt, migrate/testdata/e2e/models_v2.go.txt, migrate/testdata/e2e/models_v3.go.txt, migrate/testdata/e2e/blog_models.go.txt, migrate/testdata/e2e/manage.go.txt, migrate/testdata/e2e/expected/0001_initial.go.txt, migrate/testdata/e2e/expected/0002_auto.go.txt, migrate/testdata/e2e/expected/0003_auto.go.txt

### Phase 3: Programs query, save, delete and use transactions with QuerySets

- [x] T8: QuerySet: `Objects[T]`, immutable chaining, every lookup, `Exclude`, `OrderBy` and `Meta` ordering, `Limit`/`Offset`, `All`/`First`/`Get`/`Count`/`Exists`, bulk `Update`/`Delete`, field-name errors, row scanning (AC7)
  - Files: queryset.go, lookups.go, sqlbuild.go, scan.go, queryset_test.go, lookups_test.go, sqlbuild_test.go, testmodels_test.go
- [x] T9: `New[T]` filling tag defaults, `Save` (applying `auto_now`/`auto_now_add`), `Delete`, `Atomic` with savepoints, `Raw`, `IntegrityError` naming fields (AC8, AC10)
  - Files: save.go, atomic.go, raw.go, save_test.go, atomic_test.go, raw_test.go, errors.go, testmodels_test.go, sqlbuild_test.go, lookups_test.go

### Phase 4: Relations load explicitly, with select_related and prefetch_related

- [x] T10: Relation runtime: `ForeignKey.Get`/`Fetch`, `ManyToMany.IDs`/`All`/`Set`/`Add`/`Remove`/`Objects`, `on_delete` behaviour and `ErrProtected` (AC9)
  - Files: model.go, relations.go, relations_test.go, scan.go, save.go, testmodels_test.go
- [x] T11: `SelectRelated` (JOINs including chains, null-safe) and `PrefetchRelated` (one extra query per relation), with query-counting tests through a pgx tracer (AC9)
  - Files: queryset.go, sqlbuild.go, scan.go, selectrelated.go, prefetch.go, selectrelated_test.go, prefetch_test.go

### Phase 5: A Django developer can follow the README and run the example shop

- [x] T12: `examples/shop` (catalog models, `cmd/manage/main.go`, generated migrations, `cmd/demo/main.go` using QuerySets), a smoke test, and the README with quick start and a Django → go-painless mapping table (AC11)
  - Files: examples/shop/catalog/models.go, examples/shop/catalog/migrations/doc.go, examples/shop/catalog/migrations/0001_initial.go, examples/shop/cmd/manage/main.go, examples/shop/cmd/demo/main.go, examples/shop/shop_test.go, README.md
- [x] T13: `AGENTS.md` with only commands that were actually run and conventions seen in the code, and `CLAUDE.md` containing `@AGENTS.md` (AC11)
  - Files: AGENTS.md, CLAUDE.md

### Review fixes

- [x] T14: Fixes from the independent reviews: `Save` on a model with no column but id; IntegrityError fields from constraint names (shared `schema.UniqueName`/`UniqueTogetherName`/`ForeignKeyName`) and `ErrProtected` decided by the DELETE statement, not the server's message language; foreign key filter values limited to the related model, with Django's messages; `Atomic` without `recover`, returning fn's own error; count/join/Raw cleanups; help text saying only migrate and showmigrations need `DATABASE_URL` (AC7, AC8, AC9)
  - Files: save.go, save_test.go, testmodels_test.go, errors.go, errors_test.go, queryset.go, lookups.go, sqlbuild.go, sqlbuild_test.go, selectrelated_test.go, raw.go, atomic.go, atomic_test.go, example_test.go, schema/naming.go, migrate/sql.go, manage.go

## Results

Run on 2026-12-24: `go vet ./... && test -z "$(gofmt -l .)"` passes; `go test -count=1 -v ./...`
passes 175 tests (241 with subtests) against a `postgres:18` container, none skipped. Rerun after the last code change (the comment fixes, example_test.go and the failed-rollback test) and after the D1 re-acceptance.

- [x] AC1: `TestCatalogMatchesModels` (migrate/sql_test.go) reads pg_attribute, pg_constraint and pg_indexes: `catalog_product` columns (varchar(200) unique title, text body, nullable note, `in_stock boolean NOT NULL DEFAULT true` with an index), `category_id` FK `ON DELETE RESTRICT`, `catalog_product_tags` unique pair with cascading FKs, `(category_id, created_at DESC)` index, unique_together, `custom_shelves` (Meta.Table), `legacy_code` (db_column), quoted `order`/`user`, self-referencing `parent_id`; `TestNamesStayWithinLimit` and `TestConstraintNameTooLongIsTruncatedWithAHashAndStaysUnique` cover 63-character names; `TestTableNames` covers `catalog_orderitem`. All pass.
- [x] AC2: `TestEveryProblemAcrossModelsIsReportedAtOnce` reports all 5 problems across two models as `catalog.Model.field: ...`; one test per listed check in schema/checks_test.go, plus `TestValidModelsHaveNoProblems` and `TestTheSameModelInTwoAppsIsADuplicateTable`. All pass.
- [x] AC3: `TestEndToEnd` builds a temporary module, runs makemigrations through its manage.go for 3 model versions, compares each file to hand-written expected files, checks gofmt and `go vet`/build, `No changes detected`, `--check` exit 1/0, `--dry-run`, `--name x` → `0003_x.go`, package creation with the import line, a hand-edited RunSQL, and that the migrated schema equals one made fresh; `TestEachKindOfChange` covers every change kind; `TestCrossAppForeignKeyDependsOnLatestMigration`. All pass.
- [x] AC4: `TestEndToEnd` answers "y" (RenameField, data kept), "n" (remove + add), a `0` one-off default filling existing rows, and `--noinput` refusing naming `catalog.Product.title`; `TestModelRename`, `TestFieldRenameCandidatesAskedOneAtATime`. All pass.
- [x] AC5: `TestEndToEnd` (dependency order across blog/catalog, `painless_migrations` records, `migrate catalog 0001` restores the snapshot, `zero` drops catalog tables, `--plan`, `No migrations to apply.`, unknown target, conflicting `0003_x, 0003_y`); `TestIrreversibleRollbackChangesNothing` (`Operation RunSQL in catalog.0004_x is not reversible`), `TestFailingMigrationIsNotRecorded`, `TestConcurrentMigrateRunsOnce`, `TestRunGoRunsInsideTheTransaction`. All pass.
- [x] AC6: `TestEndToEnd` checks `showmigrations` `[X]`/`[ ]` output and runs `sqlmigrate` output (forwards and `--backwards`) by hand to reach the same schema as migrate; unknown migration error; `TestSqlmigrate` shows RunGo as a comment. All pass.
- [x] AC7: `TestEveryLookup` (every lookup, `icontains "50%"`, empty `in`, `isnull` on a column and an FK, inclusive `range`), `TestExcludeInvertsAndKeepsNulls`, `TestOrdering`, `TestGetAndFirst`, `TestCountAndExists`, `TestBulkUpdateAndDelete`, `TestReusingABaseQuerySet`, `TestInjectionAttemptIsData`, `TestLookupErrors` (sorted choices, unsupported lookup, wrong value type). All pass.
- [x] AC8: `TestNewFillsDefaults`, `TestSaveInsertsAndUpdates` (ID, timestamps in UTC, only updated_at changes), `TestSaveStoresFieldsAsTheyAre`, `TestDelete` (Save of a deleted object → ErrDoesNotExist), `TestSaveIntegrityErrors`/`TestUniqueTogetherViolationNamesBothFields`, `TestAtomicCommitsAndRollsBack`, `TestNestedAtomicUsesASavepoint`, `TestAtomicRollsBackOnPanic`. All pass.
- [x] AC9: `TestForeignKeyGetAndFetch` (not loaded, Fetch in 1 query), `TestSelectRelatedChainInOneQuery` (1 query, counted with a pgx tracer), `TestSelectRelatedOnANullKey`, `TestPrefetchRelatedTwentyProductsInTwoQueries`, `TestManyToMany` (Set/Add/Remove), `TestManyToManyWithMissingIDChangesNothing`, `TestDeletingATagRemovesItsLinks`, `TestEveryOnDeleteMode` (protect → ErrProtected, cascade, set_null). All pass.
- [x] AC10: `TestRaw` (mapping by column name, a parameter, unselected columns stay zero, empty result is a non-nil empty slice), `TestRawErrors` (unknown column named). All pass.
- [x] AC11: automated part passes: `TestShop` builds the example, migrates and runs the demo against test Postgres; `go run ./examples/shop/cmd/manage makemigrations --check` prints `No changes detected` and exits 0. The user followed the README quick start from scratch in a new folder and confirmed it works (`checked AC11`, 2026-12-24), and confirmed it again after the review fixes and the D1 re-acceptance (`checked AC11`, 2026-12-24).

Spec change on 2026-12-24: decision D1 now names `github.com/jackc/pgx/v5` and the five modules
it brings in (pgpassfile, pgservicefile, puddle/v2, x/text, x/sync), as `finish` asked; the user
accepted the trade-offs again.

## Not checked by you

None yet. One line per check you skipped, such as by saying continue without trying it.

## Explained by you

Before finishing, you explain the code in your own words, so you can own it. Your answers go here.

- **Q1: adding `Weight float64` and running makemigrations.** manage.go builds the migration graph and the target state (`FromRegistry` in migrate/state.go), then `Autodetector.Changes` (migrate/autodetector.go) checks conflicts and replays existing migrations (migrate/graph.go). `detector.run` runs its ordered diff steps; `addFields` emits `AddField` (asking the Questioner for a `OneOffDefault` since the field is non-null on an existing model), `split` names it `0002_product_weight` with leaf deps, and `verify` replays it to confirm it matches the registered models. `WriteMigration` (migrate/writer.go) renders and gofmts the Go file containing `init()` → `migrate.Register(...)` and writes it exclusively with `O_CREATE|O_EXCL` inside `<module>/catalog/migrations`.
- **Q2: the second operation of catalog.0003_x fails during migrate.** Neither the first operation of catalog.0003_x nor its row in `painless_migrations` is kept; earlier migrations from the same run stay committed. `runInTransaction` (migrate/executor.go) wraps all operations of a single migration together with `recordApplied` (migrate/recorder.go) in one transaction, so the failure triggers `tx.Rollback`. Concurrent deploys serialize via a session-level Postgres advisory lock (`lockKey` = "painless", `pg_try_advisory_lock`/`pg_advisory_lock` in `Executor.lock` over a single `*pgx.Conn`), so the second run waits and then finds nothing left to apply.
- **Q3: empty `IntegrityError.Fields` on a duplicate title.** `newIntegrityError` in errors.go finds the columns and maps them to model field names with `fieldNames`. First it tries `constraintColumns`, which matches `pgErr.ConstraintName` against migration-generated names (`schema.UniqueName`, `schema.ForeignKeyName`, `schema.UniqueTogetherName`) so it works regardless of server locale. If that returns nil, it falls back to `keyColumns(pgErr.Detail)` (parsing English `Key (...)=(...)` text) and finally to `pgErr.ColumnName` if non-empty.

## Decision records

- D1: docs/adr/0001-own-orm-on-pgx-postgres-only.md
- D2: docs/adr/0002-models-as-structs-with-one-painless-tag.md
- D3: docs/adr/0003-django-style-go-migration-files.md
- D4: docs/adr/0004-string-lookups-checked-at-query-time.md

D5 (explicit relation loading) and D6 (how tests get a Postgres) are marked not lasting in
requirements.md, so they have no record.

## Owner notes

- Where to start reading: README.md (quick start and the Django → go-painless table), then
  `examples/shop`. In the code: `queryset.go` → `sqlbuild.go`/`lookups.go` → `scan.go` for
  queries; `manage.go` → `migrate/autodetector.go` → `migrate/writer.go` for makemigrations;
  `migrate/executor.go` for migrate; `schema/` for how a struct becomes a model.
- How to tell it is broken: `go test ./...` (needs Docker or `PAINLESS_TEST_POSTGRES`; database
  tests skip, not fail, without either, so check for SKIP lines). `go run
  ./examples/shop/cmd/manage makemigrations --check` exits 1 if the example's migrations are
  stale. At runtime, startup checks list every model mistake as `app.Model.field: ...`.
- How to turn it off or undo it: this is the library itself, so there is no switch. In a
  user's project, `go run ./cmd/manage migrate <app> zero` rolls an app's tables back, and
  `sqlmigrate <app> <migration> --backwards` shows the SQL first. A migration that fails
  leaves no trace, since each one runs in a single transaction with its record.
