# How we will prove it works

Written before the code, so the tests check what was agreed and not what happened to be built.

Test command: `go test ./...`

Quality command: `go vet ./... && test -z "$(gofmt -l .)"`

Both are built into Go, so there's no new dependency. A stricter linter can come later.

**Approach.**
- **Real Postgres:** database tests use `PAINLESS_TEST_POSTGRES` if set. Otherwise they start a
  throwaway `postgres` container with the `docker` command on a free port and always remove it
  afterwards. Each test package gets a fresh database. If neither is available, they skip with a
  message.
- **Checking the schema:** we read Postgres's catalog (`information_schema`, `pg_indexes`,
  `pg_constraint`), so tests check what Postgres actually created, not the SQL we meant to
  send.
- **Migration tests:** these build a small temporary Go project that imports go-painless, run
  `makemigrations` and `migrate` through its `manage.go`, and compile the generated files.
- **Expected values are written by hand** from Django's behaviour (names, messages), not copied
  from our output.

## AC1: models map to the right schema

- **Check:** Register test models using every field type and tag option, migrate them, then read
  the Postgres catalog.
- **Expect:**
  - `catalog.Product` → table `catalog_product`, and `OrderItem` → `catalog_orderitem`.
  - `InStock` → column `in_stock boolean NOT NULL DEFAULT true`, with an index.
  - `Title` → `varchar(200)` with a unique constraint. `Body` → `text`.
  - `Note *string` → nullable.
  - `Category` → `category_id bigint NOT NULL` with an `ON DELETE RESTRICT` foreign key.
  - `Tags` → `catalog_product_tags (id, product_id, tag_id)`, unique on the pair, with foreign
    keys that cascade.
  - `Meta.Indexes` → `(category_id, created_at DESC)`. `UniqueTogether` → a unique constraint.
  - `Meta.Table` and `db_column` override the defaults.
- **Who checks:** Automated
- **Edge cases:** Model and field names that are long enough to exceed 63 characters in an index
  name → the name is truncated with a hash and is unique. A field named like a SQL keyword
  (`Order`, `User`) → quoted correctly. A self-referencing foreign key (`Category.Parent`).

## AC2: startup checks

- **Check:** Unit tests registering broken models. No database needed.
- **Expect:** One error listing every problem, e.g.
  `catalog.Product.title: string fields need max_length or text` and
  `catalog.Product.category: ForeignKey needs on_delete`. Covers every check listed in
  requirements.md.
- **Who checks:** Automated
- **Edge cases:** Five problems across two models → all five reported. A valid model → no error.
  The same model registered in two apps → a duplicate table error.

## AC3: makemigrations writes correct files

- **Check:** In the temporary project, start from no migrations and apply a sequence of model
  edits, running `makemigrations` after each: create models, add a field, remove a field, alter
  max_length / null / default / unique, add and remove an index, change unique_together, change
  Meta.Table, add and remove a many-to-many, delete a model, add a foreign key into another app.
- **Expect:**
  - Each run writes the next numbered file, with the expected operations (compared to
    hand-written expected Go files).
  - Each file is gofmt-clean and `go build` passes.
  - Applying all of them gives the same catalog as AC1 for the final models.
  - A run with no edits prints `No changes detected` and writes nothing.
  - `--check` exits 1 when there are pending changes, and 0 otherwise.
  - `--dry-run` prints and writes nothing.
  - `--name x` names the file `0003_x.go`.
  - A cross-app foreign key adds a dependency on the other app's latest migration.
- **Who checks:** Automated
- **Edge cases:** The first migration of a new app → creates the package and prints the
  `manage.go` import line. A hand-edited migration (an added `RunSQL`) → state replay still works,
  and the next makemigrations is correct.

## AC4: rename and default prompts

- **Check:** Feed answers to the prompts through stdin in the temporary project.
- **Expect:**
  - Renaming `name` → `title`: "y" generates `RenameField`, and the data survives `migrate`.
  - "n" generates `RemoveField` plus `AddField`.
  - Adding a required `int` with no default: the prompt takes `0` and the migration fills
    existing rows.
  - `--noinput` treats the rename as remove plus add, and refuses the missing default with an
    error naming the field.
- **Who checks:** Automated
- **Edge cases:** A model rename (`Item` → `Product`) is asked about the same way. Two candidates
  of the same type → asked about one at a time.

## AC5: migrate forward, back, safely

- **Check:** Integration tests on the temporary project.
- **Expect:**
  - `migrate` applies everything in dependency order across two apps, and `painless_migrations`
    lists them.
  - `migrate catalog 0001` rolls back later migrations, restoring the earlier catalog.
  - `migrate catalog zero` removes all of that app's tables.
  - A `RunSQL` without reverse → the rollback stops with
    `Operation RunSQL in catalog.0003_x is not reversible`, and nothing changes.
  - A migration whose second operation fails → its first operation is rolled back too, and it is
    not recorded.
  - Two `migrate` processes started at once → one applies, the other waits, then finds nothing to
    do.
  - Two `0003_*` leaf migrations → `Conflicting migrations detected` naming both, and nothing
    runs.
  - `--plan` prints the plan without applying.
- **Who checks:** Automated
- **Edge cases:** `migrate` with everything applied → `No migrations to apply.` An unknown target →
  error. A `RunGo` data migration runs inside the migration's transaction.

## AC6: showmigrations and sqlmigrate

- **Check:** Run both after partially applying migrations.
- **Expect:** `showmigrations` prints each app with ` [X] 0001_initial` and ` [ ] 0002_...` lines.
  `sqlmigrate catalog 0002` prints exactly the SQL that `migrate` runs, wrapped in
  `BEGIN;`/`COMMIT;`. `--backwards` prints the reverse SQL.
- **Who checks:** Automated
- **Edge cases:** `sqlmigrate` for an unknown migration → error naming it. `RunGo` shows as a
  comment, since it has no SQL.

## AC7: QuerySets

- **Check:** A fixed dataset, with one test per lookup and method.
- **Expect:**
  - Each lookup returns exactly the expected rows. `icontains "50%"` matches only a literal `%`.
    `in` with an empty list → no rows (not an SQL error). `isnull` works on nullable columns and
    foreign keys. `range` is inclusive.
  - `Exclude` inverts. `OrderBy("-price", "title")` sorts that way, and `Meta` ordering applies
    when none is given.
  - `Limit`/`Offset` slice the results.
  - `Get` returns one row, `ErrDoesNotExist` for none, and `ErrMultipleObjectsReturned` for two.
  - `First` on an empty set returns `ErrDoesNotExist`.
  - `Count`/`Exists` are correct. Bulk `Update` and `Delete` return affected counts.
  - Reusing a base QuerySet after chaining doesn't change it.
- **Who checks:** Automated
- **Edge cases:** `Filter("pricee", 1)` → `Cannot resolve keyword 'pricee' into field. Choices
  are: ...` (sorted). `Filter("price__foo", 1)` → an unsupported lookup error. A value like
  `'; DROP TABLE catalog_product; --` → treated as data, and the table still exists. A wrong value
  type (`Filter("price", "abc")`) → a clear error, not a panic.

## AC8: saving, deleting, transactions

- **Check:** Integration tests.
- **Expect:**
  - `New[Product]()` has every tag default filled in: a bool (`InStock` true), a number and a
    string.
    `Save` on it inserts it and sets `ID`, `created_at` and `updated_at`. `Save` again updates
    and changes only `updated_at` among the timestamps.
  - A field explicitly set to its zero value is stored as it is: `InStock: false` on a field with
    `default=true` saves false. A struct literal gets no defaults.
  - `Delete` removes the row.
  - A duplicate unique title → `*IntegrityError` with `Fields: ["title"]`. A `UniqueTogether`
    violation names both fields.
  - `Atomic` returning an error rolls everything back, and a nil return commits.
  - A nested `Atomic` that fails rolls back only its own part (a savepoint), while the outer part
    commits.
- **Who checks:** Automated
- **Edge cases:** `Save` on a deleted object → `ErrDoesNotExist`. A panic inside `Atomic` → rolled
  back, then the panic continues. Times come back in UTC.

## AC9: relations

- **Check:** Integration tests with Category (self-referencing parent), Product and Tag.
- **Expect:**
  - `product.Category.ID` is set after a query. `.Get()` reports "not loaded" without
    `SelectRelated`, and returns the object with it. `.Fetch` loads it with one query.
  - `SelectRelated("category__parent")` loads both levels in one query. Tests count queries with a
    pgx query tracer.
  - `PrefetchRelated("tags")` on 20 products uses exactly 2 queries in total.
  - `Tags.Set(1, 2)` then `Tags.Set(2, 3)` → links are exactly {2, 3}. `Add` of an existing link
    is a no-op.
  - Deleting a category: under `protect` → `ErrProtected`, under `cascade` → products gone, under
    `set_null` → parent cleared.
- **Who checks:** Automated
- **Edge cases:** `SelectRelated` on a null foreign key → `.Get()` reports not loaded / null, no
  crash. `Set` with a non-existent tag id → an error, and no partial change. Deleting a tag removes
  its join rows.

## AC10: Raw

- **Check:** `Raw[Product]` with a hand-written SELECT, including a parameter.
- **Expect:** Rows map into structs by column name. Columns missing from the SELECT stay at
  their zero value. An unknown column → an error naming it.
- **Who checks:** Automated
- **Edge cases:** An empty result → an empty slice, not nil and no error.

## AC11: example app and docs

- **Check:** An automated smoke test builds `examples/shop`, runs its `manage.go migrate`, and runs
  the example program against the test Postgres. Then you follow the README from scratch in a
  new folder.
- **Expect:** The example migrates and prints the expected query results. The README quick start
  works as written. The Django → go-painless mapping table covers models, fields, Meta,
  migrations commands, QuerySet methods, lookups and transactions. `AGENTS.md` lists only commands
  that were actually run. `CLAUDE.md` is `@AGENTS.md`.
- **Who checks:** By you (the smoke test is also automated)
- **Edge cases:** None. This is a reading and trying check.
