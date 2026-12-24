# orm-core: a Django-style ORM and migrations for Go

## Scope

- **Kind:** MVP
- **Delivery:** In phases. The user tries the result after each phase:
  1. Models and schema: the `painless` tag, field types, `Meta()`, apps, naming, startup checks,
     database connection, Postgres test harness.
  2. Migrations: operations, state replay, `makemigrations` (autodetector writing Go files),
     `migrate` forward and back, `showmigrations`, `sqlmigrate`, `manage.go`.
  3. QuerySet: `Objects[T]`, lookups, ordering, slicing, `Get`/`All`/`Count`/`Exists`, save, delete,
     bulk update and delete, `Atomic` transactions, raw SQL.
  4. Relations: `ForeignKey[T]` and `ManyToMany[T]` at runtime, `on_delete`, `SelectRelated`,
     `PrefetchRelated`.
  5. Example app, README with a Django → go-painless mapping table, `AGENTS.md` and `CLAUDE.md`.

## Why

go-painless is for Django class-based-view developers moving to Go. Go's database libraries
(GORM, sqlc, database/sql) don't work like Django's ORM. Field options live in library-specific
tags, table names follow other conventions, there's no `makemigrations`, and GORM in particular
needs extra fields and tags that a Django-style model can't express (checked in GORM's source:
it reads only the `gorm` tag, needs an explicit `CategoryID` field for belongs-to, and its naming
hook only sees the struct name). The planned DRF-style API layer (spec drf-core) needs a model
layer that thinks like Django. This spec builds it. drf-core will be built on top afterwards.

## Goals

- Models written like Django models: one `painless` struct tag with Django's option names, and a
  `Meta()` method for table name, ordering, indexes and unique_together.
- Django's migration workflow: `makemigrations` writes reviewable migration files, `migrate`
  applies or rolls them back, `showmigrations` and `sqlmigrate` work like Django's.
- A QuerySet API close to Django's: `Filter`, `Exclude`, `OrderBy`, lookups such as `price__gte`,
  `Get`, `Count`, `SelectRelated`, `PrefetchRelated`, and transactions with `Atomic`.
- Django's naming, so a Django developer recognises the database: `catalog_product`,
  `category_id`, `catalog_product_tags`.

## Non-goals

Deferred to later specs, so nothing is lost:

- The REST layer (spec drf-core, reworked onto this ORM next).
- Databases other than Postgres.
- Lookups across relations (`Filter("category__name", ...)`), `Q` objects with OR, `F`
  expressions, aggregates and annotations (`Sum`, `Count` per group), `values()` /
  `values_list()`, `distinct`, subqueries.
- Reverse relations (`category.product_set`, `related_name`), prefetching reverse foreign keys,
  one-to-one fields, generic relations, model inheritance.
- Signals, custom managers, model `save()` overrides and lifecycle hooks.
- Migration squashing, `--fake` and `--fake-initial`, automatic data migrations, `makemigrations
  --merge` for conflicting branches. A conflict is detected and reported, but not merged.
- Field types beyond the list below: no decimal, UUID, JSON, date-only, duration, binary,
  choices/enums, files. Custom primary keys (every model gets a `bigint` `id`).
- Connection routing across several databases, read replicas.

## How it works

**A models file** (`catalog/models.go`):

```go
package catalog

type Category struct {
    painless.Model                                         // id bigserial primary key
    Name   string                        `painless:"max_length=100,unique"`
    Parent painless.ForeignKey[Category] `painless:"null,on_delete=set_null"`
}

type Product struct {
    painless.Model
    Title     string                        `painless:"max_length=200,unique,verbose_name=title"`
    Body      string                        `painless:"text,blank"`
    Price     float64                       `painless:"default=0"`
    InStock   bool                          `painless:"default=true,db_index"`
    Note      *string                       `painless:"max_length=500"`   // pointer = null=True
    CreatedAt time.Time                     `painless:"auto_now_add"`
    UpdatedAt time.Time                     `painless:"auto_now"`
    Category  painless.ForeignKey[Category] `painless:"on_delete=protect"`
    Tags      painless.ManyToMany[Tag]
}

func (Product) Meta() painless.Meta {
    return painless.Meta{
        Table:          "",                                // default: catalog_product
        Ordering:       []string{"-created_at"},
        Indexes:        []painless.Index{{Fields: []string{"category", "-created_at"}}},
        UniqueTogether: [][]string{{"category", "title"}},
    }
}
```

**Field types:**

| Go type | Column |
|---|---|
| `string` with `max_length=n` | `varchar(n)` |
| `string` with `text` | `text` |
| `int`, `int64` | `bigint` |
| `int32` / `int16` | `integer` / `smallint` |
| `float64` / `float32` | `double precision` / `real` |
| `bool` | `boolean` |
| `time.Time` | `timestamptz` (stored and returned in UTC) |
| `*T` of any of these | the same, nullable |
| `painless.ForeignKey[T]` | `<name>_id bigint` with a foreign key constraint |
| `painless.ManyToMany[T]` | a join table `<table>_<name>` with `<model>_id` and `<target>_id` |

**Tag options** (Django's names): `max_length`, `text`, `unique`, `db_index`, `default`,
`auto_now_add`, `auto_now`, `db_column`, `blank` and `verbose_name` (stored for the API layer's
validation and messages), `null` (only on `ForeignKey`, since other fields use a pointer),
`on_delete` (`cascade`, `protect`, `set_null`, `restrict`, `do_nothing`), and `db_table` on a
`ManyToMany` to name the join table.

**Names follow Django:** a field's name is its Go name in snake_case (`InStock` → `in_stock`),
and that is also its column, unless `db_column` says otherwise. The default table name is
`<app label>_<lowercased model name>` (`OrderItem` → `catalog_orderitem`), exactly like Django's
`db_table` default. Generated index and constraint names stay within Postgres's 63-character
limit by truncating and adding a short hash.

**Startup checks** (like Django's system checks) run in `painless.Manage` and in `painless.Setup`
for applications. They list *every* problem at once, each with `app.Model.field: message`:
- a string without `max_length` or `text`
- an unknown tag option
- `null` on a non-`ForeignKey` field
- a `ForeignKey` without `on_delete`, or `set_null` without `null`
- a relation to a model that isn't registered
- unknown fields in `Meta()`
- two models with the same table name
- an unsupported Go type

**Apps and manage.go** (like `manage.py`), in the user's project at `cmd/manage/main.go`:

```go
func main() {
    painless.Manage(
        painless.App("catalog", catalog.Category{}, catalog.Product{}, catalog.Tag{}),
    )
}
// plus one blank import per app's migrations package, e.g. _ "shop/catalog/migrations"
```

| Command | Does |
|---|---|
| `go run ./cmd/manage makemigrations [app] [--name x] [--dry-run] [--check] [--noinput]` | Compares the models to the state rebuilt from existing migrations and writes `catalog/migrations/0002_<auto name>.go`. `--check` exits 1 if changes are pending (for CI). |
| `go run ./cmd/manage migrate [app] [target or zero] [--plan]` | Applies or rolls back migrations up to the target. |
| `go run ./cmd/manage showmigrations` | Lists migrations with `[X]` or `[ ]`. |
| `go run ./cmd/manage sqlmigrate app 0002 [--backwards]` | Prints the SQL without running it. |

The very first `makemigrations` for an app creates the package and prints the one import line
to add to `manage.go`. Migrations are compiled in, so a deploy needs only the binary.

**Migration files** are generated Go code that you may edit, like Django's:
- `migrate.Register("catalog", migrate.Migration{Name, Dependencies, Operations})`.
- Operations: `CreateModel`, `DeleteModel`, `RenameModel`, `AlterModelTable`, `AddField`,
  `RemoveField`, `AlterField`, `RenameField`, `AddIndex`, `RemoveIndex`, `AlterUniqueTogether`,
  `RunSQL` (with optional reverse SQL) and `RunGo` (a data migration, with an optional reverse
  function).
- The schema "as of" any migration is rebuilt by replaying operations, as Django does, so there's
  no snapshot file.
- Dependencies cover the app's previous migration, plus other apps' migrations when a foreign
  key points into them.

**The autodetector** detects new, removed and changed models, fields, indexes, unique_together,
table names and many-to-many join tables. Like Django, it protects data:
- When a field disappears and one of the same type appears on the same model, it asks "Was
  product.name renamed to product.title? [y/N]". The same applies to models.
- Adding a non-null field without a default to an existing model makes it ask for a one-off
  default.
- `--noinput` assumes "no rename" and refuses to invent a default.

**migrate:**
- Takes a Postgres advisory lock, so two deploys can't migrate at once.
- Runs each migration in its own transaction (Postgres supports transactional DDL), and records
  it in `painless_migrations` (app, name, applied_at).
- Rolling back runs each operation's reverse. `RunSQL` or `RunGo` without a reverse, or a
  `DeleteModel` reverse, behave like Django: irreversible operations stop the rollback with an
  error that names them.
- Two leaf migrations in one app (from two git branches) are reported as a conflict, and nothing
  runs.

**QuerySets** (chaining returns a new QuerySet, so reusing one is safe; nothing hits the database
until a terminal method):

```go
db, err := painless.Connect(ctx, os.Getenv("DATABASE_URL"))   // pgx connection pool

qs := painless.Objects[catalog.Product](db).
    Filter("price__gte", 10).
    Exclude("title__icontains", "old").
    OrderBy("-created_at", "title").
    SelectRelated("category").
    PrefetchRelated("tags")

products, err := qs.Limit(20).Offset(40).All(ctx)
p, err := painless.Objects[catalog.Product](db).Get(ctx, "id", 5)  // ErrDoesNotExist / ErrMultipleObjectsReturned
n, err := qs.Count(ctx)
ok, err := qs.Exists(ctx)
updated, err := qs.Update(ctx, painless.Set{"in_stock": false})    // bulk UPDATE
deleted, err := qs.Delete(ctx)                                      // bulk DELETE

p := painless.New[catalog.Product]()  // a new Product with its tag defaults filled in, like Django's Product()
err = painless.Save(ctx, db, &p)     // INSERT when ID is 0, else UPDATE; applies auto_now(_add); saves the other fields as they are
err = painless.Delete(ctx, db, &p)
err = painless.Atomic(ctx, db, func(tx painless.DB) error { ... })  // nested Atomic = savepoint
rows, err := painless.Raw[catalog.Product](ctx, db, "SELECT * FROM catalog_product WHERE ...", args...)
```

- **Lookups:** `exact` (default), `iexact`, `contains`, `icontains`, `startswith`,
  `istartswith`, `endswith`, `iendswith`, `gt`, `gte`, `lt`, `lte`, `in`, `isnull`, `range`. Values
  are always sent as SQL parameters, and `%`/`_` in `contains`-style lookups match literally.
- **Field names** in `Filter` and `OrderBy` are checked against the model. A typo returns an error
  at the terminal method: `Cannot resolve keyword 'pricee' into field. Choices are: body,
  category, created_at, id, ...`.
- **Relations:** `ForeignKey[T]` always holds `.ID`. `.Get()` returns the related object if
  `SelectRelated` loaded it, and `.Fetch(ctx, db)` loads it with one query. `SelectRelated` joins
  forward foreign keys, including chains like `category__parent`. `ManyToMany[T]` offers
  `.IDs()`, `.All(ctx, db)`, `.Set/Add/Remove(ctx, db, ids...)`, and `.Objects()` after
  `PrefetchRelated`, which loads a whole list's links in one extra query.
- **on_delete** is enforced by the database (`ON DELETE CASCADE / RESTRICT / SET NULL / NO
  ACTION`). Deleting a protected row returns `painless.ErrProtected`, like Django's
  `ProtectedError`.
- **Defaults:** a Go struct can't tell a field left unset from one set to its zero value, so
  `Save` stores every field as it is (`InStock: false` stays false). `New[T]()` returns a value
  with every `default=` already filled in, which is how Django's `Product()` behaves. A struct
  literal such as `Product{Title: "x"}` gets no defaults.
- **A unique violation** returns `*painless.IntegrityError` naming the field(s). This is what the
  API layer will turn into "product with this title already exists."

**Inside:** packages `painless` (models, QuerySet, DB) and `painless/migrate` (operations,
autodetector, executor, writer) at the repo root. Dependencies: `github.com/jackc/pgx/v5` (the
Postgres driver and pool). Everything else uses Go's standard library: `reflect` for models,
`go/format` for writing migration files.

## Decisions

### D1: What does go-painless build on for the database?

- **Chosen:** Its own ORM on pgx, Postgres only, replacing GORM.
- **Packages:** `github.com/jackc/pgx/v5` (v5.13.0) is the one direct dependency: the Postgres
  driver (`pgconn`, the wire protocol) and connection pool (`pgxpool`). It brings five modules
  of its own. They are listed in go.mod as `// indirect`, and none is imported by go-painless:
  - `github.com/jackc/pgpassfile`: reads `~/.pgpass` passwords for a connection URL (pgconn).
  - `github.com/jackc/pgservicefile`: reads `pg_service.conf` service entries (pgconn).
  - `github.com/jackc/puddle/v2`: the generic resource pool under `pgxpool`.
  - `golang.org/x/text`: SASLprep (`secure/precis`) for SCRAM password authentication (pgconn).
  - `golang.org/x/sync`: used only by pgx's own tests (`errgroup`). Go's module graph lists it
    in go.mod all the same.

  Why not write them ourselves: they are the driver's internals, and a Postgres wire-protocol
  driver, pool and SCRAM auth are far outside this project's scope. `go mod why -m` confirms
  each one comes in through pgx.

  They really exist: `go mod tidy` fetched each from the Go module proxy, and go.sum holds
  their checksums.

  Maintenance:
  - pgx is the most widely used Postgres driver for Go, maintained by Jack Christensen (jackc),
    who also maintains pgpassfile, pgservicefile and puddle.
  - The `golang.org/x` modules are maintained by the Go team.
  - pgservicefile's latest version dates from 2024-06. It is a small, finished parser, and pgx
    keeps depending on it.
- **Why:** The user wants Django-style models (one `painless` tag, Django naming, Django
  migrations). GORM's source shows it reads only `gorm` tags, needs a `CategoryID` field for
  foreign keys and a `many2many` tag, and its naming hook sees only the struct name, so we would
  be fighting it at every step.
- **You give up:** GORM's maturity and ecosystem. We own SQL generation, NULL handling, type
  scanning and injection safety. Users can't use GORM plugins.
- **Breaks when:** Users need features of mature ORMs that we don't have yet (complex joins,
  aggregates). `Raw` and direct pgx access are the escape hatches.
- **Rejected:** Keep GORM with hybrid tags (two tag systems, the Django feel leaks). Standard GORM
  tags (not Django-like).
- **Lasting:** Yes. Every model and query in every user project depends on it.

### D2: How are models declared?

- **Chosen:** Go structs embedding `painless.Model`, one `painless` tag per field with Django
  option names, pointer means nullable, `ForeignKey[T]` and `ManyToMany[T]` types, and an
  optional `Meta()` method. Explicit app labels via `painless.App("catalog", ...)`.
- **Why:** It reads like `models.py` for a Django developer.
- **You give up:** Tag typos are found at startup (by the checks), not at compile time. Relation
  fields are wrapper types (`.ID`, `.Get()`), not plain structs. Tag defaults are filled in by
  `New[T]()`, not by struct literals, since Go can't tell an unset field from a zero one.
- **Breaks when:** Users need compile-time checking of field options. That would need generated
  code. (Self-referencing relations compile, as R2 confirmed.)
- **Rejected:** Standard Go tags (`json`, `gorm`, `validate`). Typed field helpers via code
  generation.
- **Lasting:** Yes. It's the core API users write.

### D3: How do schema changes reach the database?

- **Chosen:** Django-style migration files as generated Go operations, applied by `migrate`
  through a user-owned `manage.go`, recorded in `painless_migrations`, rolled back by reversing
  operations.
- **Why:** It's the workflow Django developers know. Go files allow data migrations (`RunGo`),
  and replaying operations needs no snapshot.
- **You give up:** Roughly double the work of add-only auto-sync. Migration files must compile.
  The first migration of each app needs one import line in `manage.go`. Data migrations use
  today's model structs, not historical ones as in Django, so old `RunGo` code can break if models
  change (the README warns: use `RunSQL` or raw SQL in data migrations).
- **Breaks when:** Teams want plain SQL migrations for DBAs or other tools. `sqlmigrate` prints
  them, but files stay Go.
- **Rejected:** Add-only auto-sync (no history or rollback). SQL up/down files with a snapshot (no
  Go data migrations, snapshot drift).
- **Lasting:** Yes. Users' migration histories depend on the format.

### D4: How are queries written?

- **Chosen:** Django-style string lookups (`Filter("price__gte", 10)`), checked against the model
  when the query runs, always parameterised. Immutable chaining. Errors are returned by terminal
  methods (`All`, `Get`, `Count`, ...).
- **Why:** It's what Django developers type. It needs no code generation.
- **You give up:** Typos are runtime errors, not compile errors.
- **Breaks when:** Large codebases want compile-time safety. Typed helpers could be generated
  later on top.
- **Rejected:** Typed field helpers (needs generated code, less like Django).
- **Lasting:** Yes. Every query in user code uses it.

### D5: How do related objects load?

- **Chosen:** Explicit: `.ID` always, `.Fetch(ctx, db)` for one object, `SelectRelated` (JOINs,
  forward foreign keys including chains) and `PrefetchRelated` (many-to-many, one extra query per
  relation).
- **Why:** Go has no hidden attribute access, so lazy loading would hide queries anyway. Explicit
  loading avoids N+1 surprises, and select/prefetch are the Django tools for it.
- **You give up:** `product.Category.Name` doesn't work unless loaded. `.Get()` reports whether it
  was loaded. No reverse relations yet.
- **Breaks when:** Reverse relations or prefetching reverse foreign keys are needed (a later spec).
- **Rejected:** IDs plus fetch only (N+1 in custom code). Lazy loading (impossible without hidden
  queries).
- **Lasting:** No. Adding loading strategies later doesn't break existing code.

### D6: How do tests get a Postgres?

- **Chosen:** A throwaway `postgres` container started with the `docker` command, or
  `PAINLESS_TEST_POSTGRES` if set. Each test package gets a fresh database. Database tests skip
  with a message if neither is available.
- **Why:** It's the real database users run, and it adds no Go dependency.
- **You give up:** Running the full test suite needs Docker or a URL.
- **Breaks when:** CI has no Docker. Set `PAINLESS_TEST_POSTGRES` then.
- **Rejected:** testcontainers-go (a heavy dependency). Env var only (too easy to skip).
- **Lasting:** No.

## Acceptance criteria

- AC1: Models using every field type and tag option map to the documented columns, names and
  constraints. Default table names match Django's rule.
- AC2: Startup checks report every listed model mistake at once, each naming `app.Model.field`.
- AC3: `makemigrations` writes a gofmt-clean Go migration that compiles, for each kind of change
  the autodetector covers. Running it again with no model change says "No changes detected". With
  `--check`, it exits 1 when changes are pending.
- AC4: The autodetector asks about renames and one-off defaults as described, and `--noinput`
  behaves as described.
- AC5: `migrate` applies migrations in dependency order across apps, records them, and rolls back
  to any target or `zero`. Irreversible operations stop a rollback with a clear error. A failing
  migration leaves the database and `painless_migrations` unchanged. Concurrent `migrate` runs
  don't both apply. Two leaf migrations in one app are reported as a conflict.
- AC6: `showmigrations` and `sqlmigrate` (forwards and backwards) print the expected output.
- AC7: QuerySets support every listed lookup, `Exclude`, ordering (including `Meta` ordering),
  limit/offset, `All`, `First`, `Get` (with both errors), `Count`, `Exists`, bulk `Update` and
  `Delete`. Unknown field names give the documented error.
- AC8: `New` fills tag defaults. `Save` inserts and updates, applying `auto_now`/`auto_now_add`. `Delete`
  removes. Unique violations return `IntegrityError` naming the field. `Atomic` commits, rolls
  back on error, and nests with savepoints.
- AC9: `ForeignKey` and `ManyToMany` work as described, including `SelectRelated` chains,
  `PrefetchRelated` in one extra query, every `on_delete` mode, and `ErrProtected`.
- AC10: `Raw` maps rows into model structs.
- AC11: The `examples/shop` app (models, `manage.go`, migrations, a small program using QuerySets)
  works when following the README from scratch. The README includes a Django → go-painless
  mapping table. `AGENTS.md` and a one-line `CLAUDE.md` exist.

## Risks

- **Owning an ORM means owning SQL safety and correctness.** All values go through parameters.
  Identifiers come only from the validated schema, never from user input. Tests cover injection
  attempts.
- **The autodetector can generate destructive migrations** (dropping a column on a missed rename).
  The rename prompts, `--dry-run`, `sqlmigrate`, and reviewing files before `migrate` reduce
  this, and the README says to review them.
- **The scope is large:** an ORM plus migrations is several weeks of work. Five phases with a stop
  after each let us reassess.
- **The migration file format is hard to change once users have histories.** Release as `v0.x`,
  and the README says the format may change before v1.
- **pgx behaviour** (type mapping, error codes such as 23505 and 23503) is assumed. Integration
  tests against real Postgres check it in phase 1.

## Open questions

- [x] R1: What Go module path will go-painless be published under? `github.com/Samarthegde/go-painless` (packages `github.com/Samarthegde/go-painless` for `painless` and `github.com/Samarthegde/go-painless/migrate`). Source: the user's answer in the planning conversation, 2026-12-24.
- [x] R2: Does a self-referencing generic field compile on Go 1.27? Yes: `type Category struct { ID int64; Parent ForeignKey[Category]; Children ManyToMany[Category] }` with `ForeignKey[T]{ID int64; obj *T}` and `ManyToMany[T]{ids []int64; objs []T}` compiled and printed `ok 1 2`. Source: experiment run by the user with go1.27.3 linux/amd64 in /tmp/r2, 2026-12-24.
