# AGENTS.md

go-painless is a Django-style ORM and migrations for Go, on Postgres only, with a Django REST
framework–style API layer in `rest`. Module `github.com/Samarthegde/go-painless`; the root
package is `painless`.

## Layout

- `/` (package `painless`): models (`model.go`, `app.go`), QuerySets (`queryset.go`,
  `lookups.go`, `sqlbuild.go`, `scan.go`), `Save`/`Delete`/`New` (`save.go`), `Atomic`,
  `Raw`, relations (`relations.go`, `selectrelated.go`, `prefetch.go`), `Q` objects (`q.go`),
  `painless.Date` (`date.go`, defined in `schema/types.go`), errors, and `Manage` with its
  commands (`manage.go`), which other packages extend with `Command`.
- `schema/`: the `painless` tag parser, Go type → column mapping, Django naming, the model
  registry and the startup checks.
- `migrate/`: operations, state replay, the dependency graph, the executor, the autodetector,
  the questioner and the writer of migration files.
- `rest/`: the DRF-style layer: `ModelSerializer` and declared fields (`serializer.go`,
  `fields.go`, `declared.go`), validation (`validate.go`), `ModelViewSet`, hooks and actions
  (`viewset.go`, `hooks.go`, `tags.go`), the router and `URLPatterns`/`Include` (`router.go`,
  `urls.go`), pagination (`pagination.go`), filter backends (`filters.go`), raised errors
  (`raise.go`, `errors.go`), the `Request` (`request.go`), and `runserver`/`startapp`
  (`commands.go`).
- `internal/pgtest/`: gives each test package a fresh Postgres database.
- `examples/shop/`: the example project the README walks through: the `catalog` app with its
  serializers, views and urls, the project's `urls.go` and `settings.go`, and smoke tests of the
  ORM demo and of the API under `runserver`.
- `specs/`: feature specs (requirements, test plan, tasks).

## Commands

These were run in this repository and pass:

```sh
go test ./...                                    # every test; database tests start Docker
go vet ./... && test -z "$(gofmt -l .)"          # the quality check
go test ./examples/...                           # only the example shop's smoke tests (ORM demo and API)
go run ./examples/shop/cmd/manage makemigrations --check   # exits 1 if the example's migrations are stale
go run ./examples/shop/cmd/manage migrate        # needs DATABASE_URL
go run ./examples/shop/cmd/demo                  # needs DATABASE_URL, after migrate
go run ./examples/shop/cmd/manage runserver [addr]   # the example's API; needs DATABASE_URL, after migrate
go run ./examples/shop/cmd/manage help           # lists every command, runserver and startapp included
```

Database tests use the server at `PAINLESS_TEST_POSTGRES` if it is set, or else start a
`postgres:18` container with the `docker` command and remove it afterwards. With neither,
they skip with a message rather than fail.

## Conventions

- Dependencies: only `github.com/jackc/pgx/v5`; everything else is the standard library.
  Adding a package is a decision for `specs/`, not an implementation detail.
- SQL safety: values always go as parameters (`$1`, ...). Identifiers come only from the
  validated schema and are quoted (`quote` in `sqlbuild.go` and in `migrate/sql.go`), never
  from user input.
- Django parity: names, defaults and messages follow Django's (`catalog_product`,
  `category_id`, `Cannot resolve keyword 'x' into field. Choices are: ...`,
  `No changes detected`). Check Django's behaviour before inventing a message. In `rest`, the
  same goes for DRF 3.18 and django-filter: read their source before choosing a status code, a
  message or how lenient a parameter is.
- Errors from the library start with `painless: `, and sentinel errors (`ErrDoesNotExist`,
  `ErrProtected`, ...) are wrapped so callers use `errors.Is` / `errors.As`. `manage`
  commands print Django's capitalised messages without the prefix (`CommandError: ...`,
  `SystemCheckError: ...`, `Error: That port is already in use.`).
- In `rest`, hooks and actions raise rather than return errors (`Raise`, `Check`, `Must`), and
  the router recovers them; client errors are DRF's bodies, anything else a logged 500.
  Configuration mistakes are collected as `problem`s and reported all at once by `Handler`,
  `URLPatterns.Handler` and `runserver`. The one exception is what an overridden
  `GetSerializer` returns per request: it is checked when used, and a bad one is a logged 500.
- Tests: a package with database tests calls `pgtest.Main` from `TestMain` and gets its URL
  from `pgtest.URL(t)`. Tests in one package isolate themselves in a Postgres schema of their
  own (`schemaURL`). Expected values are written by hand from Django's behaviour, not copied
  from our output.
- `rest` tests serve the API with `httptest` on a schema made by the test models' real
  migrations (`rest/helpers_test.go`), and count queries with the pgx tracer when a list must
  not query per row.
- Migration end-to-end tests (`migrate/e2e_test.go`) build a temporary module that uses this
  repository through a `replace` directive, run its `manage.go`, and compile the generated
  files; expected migration files live in `migrate/testdata/e2e/expected/`.
- `examples/shop/catalog/migrations/` is generated by `makemigrations`, never written by
  hand. After changing the example's models, run `makemigrations` and commit the new file;
  the smoke test fails while `--check` reports pending changes.
- Every exported identifier has a doc comment; code is gofmt-clean.
