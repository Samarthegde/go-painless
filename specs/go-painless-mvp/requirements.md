# go-painless MVP

> **Status: Parked (2026-12-24).** The user decided to build a DRF-style framework first
> ([../drf-core/requirements.md](../drf-core/requirements.md)). This generator will be reworked
> later to emit code that uses that framework. Do not accept or build this spec as it stands.

## Scope

- **Kind:** MVP
- **Delivery:** In phases. The user tries the result after each phase:
  1. Read and validate the diagram (`painless validate`).
  2. Generate a project that compiles and starts: models, database setup, server skeleton.
  3. Generate the REST API: CRUD handlers, routes, relations, filtering, ordering, pagination, hooks.
  4. Generate tests, re-run behaviour (manifest, stale files), README, AGENTS.md.

## Why

Go developers who build REST APIs hand-write the same layers for every model: struct, table
setup, handlers, routes, validation, pagination and tests. Python has django-sage-painless,
which generates these from a JSON diagram, but it relies on Django being present. Go has no
equivalent full framework, so a Go tool must generate the whole project skeleton too.
go-painless will be released as open source, so the diagram format and error messages must be
clear to strangers from the first release.

## Goals

- A CLI, `painless`, installable with `go install`, that turns one YAML diagram into a Go REST
  API project that builds, runs, and passes its own generated tests with no hand edits.
- A documented, versioned YAML diagram format (`version: 1`).
- Generated projects keep the user's own code safe when the generator is run again.

## Non-goals

Deferred to later specs, so nothing is lost:

- JSON diagrams. YAML only (the user's choice). Diagrams written for django-sage-painless are not
  accepted.
- Dockerfile, docker-compose, gunicorn-style deploy files, CI files.
- Caching (Redis), authentication, permissions, rate limiting, CORS.
- PATCH (partial update). Only PUT (full replace) is generated.
- Filter operators beyond exact match (no `__icontains`, ranges, search), nested filtering
  across relations.
- Nested sub-endpoints for relations (`/products/{id}/tags`).
- Versioned migration files and down migrations. Tables are created with GORM AutoMigrate.
- Field types beyond the MVP list (no decimal, uuid, json, file/image, enum).
- OpenAPI/Swagger output, an admin UI, other routers (chi, net/http) or ORMs as options.
- Smart merging of user edits *inside* `_gen.go` files: those are always rewritten.
- Any database other than Postgres, including SQLite (dropped by the user, so generated projects
  have no CGO driver and one database to test).
- testcontainers-go or any other Go test dependency for starting Postgres.

## How it works

**What the user does**

```
go install github.com/OWNER/go-painless/cmd/painless@latest   # module path: see R3
painless validate -d shop.yaml
painless generate -d shop.yaml -o ./shop
docker run -d -e POSTGRES_PASSWORD=x -p 5432:5432 postgres   # shown in the generated README
cd shop
DATABASE_URL=postgres://postgres:x@localhost:5432/postgres go run ./cmd/server   # API on :8080
TEST_DATABASE_URL=postgres://postgres:x@localhost:5432/postgres go test ./...    # generated tests pass
```

**The diagram** (`shop.yaml`):

```yaml
version: 1
project:
  name: shop
  module: github.com/acme/shop
apps:
  - name: catalog
    models:
      - name: Category
        fields:
          - { name: name, type: string, max_length: 100, required: true, unique: true }
      - name: Tag
        fields:
          - { name: label, type: string, max_length: 50, required: true }
      - name: Product
        filter_fields: [category, in_stock]
        ordering_fields: [price, created_at]
        fields:
          - { name: title, type: string, max_length: 200, required: true }
          - { name: price, type: float, required: true }
          - { name: in_stock, type: bool, default: true }
          - { name: category, type: foreign_key, to: Category, on_delete: restrict }
          - { name: tags, type: many_to_many, to: Tag }
```

- Field types: `string` (needs `max_length`), `text`, `int`, `float`, `bool`, `datetime`,
  `foreign_key`, `one_to_one`, `many_to_many`.
- Options: `required`, `unique`, `default`, `max_length`, `to` (`Model` in the same app, or
  `app.Model`), `on_delete` (`cascade`, `restrict`, `set_null`; `set_null` requires the field
  to not be `required`).
- Every model automatically gets `id`, `created_at` and `updated_at`.
- Unknown keys, unknown types, duplicate names, relations to missing models, filter or
  ordering fields that don't exist, and unsupported `version` values are errors. Each error
  gives the file, line and path, e.g. `shop.yaml:14: apps[0].models[2].fields[1].type: unknown
  type "strng" (did you mean "string"?)`. All errors are reported at once, not just the first.

**The generated project**

```
shop/
  go.mod                           generated, rewritten each run
  .painless/manifest.json          which files go-painless owns, and the generator version
  cmd/server/main.go               created once, yours (add middleware here)
  internal/server/server_gen.go    builds the gin router, opens the DB, runs AutoMigrate
  internal/db/db_gen.go            connects to Postgres from DATABASE_URL (required)
  internal/catalog/models_gen.go   GORM structs
  internal/catalog/handlers_gen.go CRUD handlers
  internal/catalog/routes_gen.go   route registration
  internal/catalog/handlers_gen_test.go
  internal/catalog/product_hooks.go  created once, yours: BeforeCreate/AfterCreate/BeforeUpdate/
                                     AfterUpdate/BeforeDelete/AfterDelete, empty by default
  internal/catalog/routes_custom.go  created once, yours: extra endpoints
```

Every `_gen.go` file starts with Go's standard `// Code generated by go-painless. DO NOT EDIT.`
line.

**The generated API** (per model, e.g. Product under `/api/catalog/products`):

| Request | Result |
|---|---|
| `GET /` | `200 {"count": N, "results": [...]}`. `?limit=` (default 20, max 100), `?offset=`, exact-match filters on `filter_fields`, `?ordering=price` or `-price` on `ordering_fields`. Unknown parameter or bad value → `400` |
| `POST /` | `201` with the created object. Many-to-many as `"tag_ids": [1,2]`, foreign key as `"category_id": 3` |
| `GET /{id}` | `200`, or `404` |
| `PUT /{id}` | `200`, or `404`. Full replace, including the many-to-many ID list |
| `DELETE /{id}` | `204`, `404`, or `409` when `on_delete: restrict` blocks it |

Errors are JSON: `{"error": "...", "fields": {"title": "required"}}`. Validation failure → `400`,
unique violation → `409`, foreign key or many-to-many ID that does not exist → `400`.
A hook that returns an error stops the request. The handler returns `400` with the hook's
message (hooks can return a typed error to choose another status).

**Running it again** (`painless generate` on an existing folder):

- Empty or missing folder: generate everything.
- Folder with `.painless/manifest.json`: rewrite every `_gen.go` file and `go.mod`, create
  missing hook and custom files, never touch existing ones, and delete `_gen.go` files the
  manifest lists that the diagram no longer produces. A hook file whose model is gone is not
  deleted. Its path is printed as a warning, because it will no longer compile.
- Non-empty folder without a manifest: refuse with a message, change nothing.
- Invalid diagram: change nothing at all. Files are written only after validation passes and all
  output has rendered and passed `go/format`.

**When the database is missing:** the generated server exits with a clear message if
`DATABASE_URL` is unset or Postgres is unreachable (naming the host, never the password), instead
of panicking. Generated tests skip with a message telling you to set `TEST_DATABASE_URL`.

After writing, the generator runs `go mod tidy` in the output folder. If that fails (offline, no
`go` on PATH), it prints a warning and the command to run, and still exits 0.

**Inside the generator:** goccy/go-yaml parses the file into a syntax tree that keeps line
numbers. The validator walks that tree, so it catches unknown keys itself without relying on a
library strict mode. It then decodes into Go structs and builds an internal model. Files are rendered
with `text/template` (templates embedded with `embed`) and formatted with `go/format`. The CLI
uses the standard `flag` package. The generator has one dependency: `github.com/goccy/go-yaml`.

## Decisions

### D1: What diagram format?

- **Chosen:** Our own versioned YAML format (`version: 1`), inspired by django-sage-painless
  but designed for Go.
- **Why:** Open source users write these files by hand, and YAML allows comments. The user
  compared both formats side by side and chose YAML. Django-specific options make no sense in Go.
- **You give up:** Diagrams cannot be shared with django-sage-painless. No JSON input, so tools
  that emit diagrams must emit YAML. One generator dependency (goccy/go-yaml, a spare-time
  project), plus YAML traps like indentation mistakes.
- **Breaks when:** Users mostly generate diagrams from other tools (add JSON then), or the format
  must change incompatibly (bump `version`, keep reading `1`).
- **Rejected:** Compatible with django-sage-painless (Django baggage, needs its exact schema).
  JSON (no comments). Both (the user chose YAML only).
- **Lasting:** Yes. Users' diagram files depend on it once released.

### D2: How do generated projects talk to the database?

- **Chosen:** GORM, with tables created by AutoMigrate at startup.
- **Why:** Closest to the Django ORM. Relations and table creation come almost free, which keeps
  the generator small.
- **You give up:** Runtime reflection ("magic") that some Go developers avoid, and no versioned
  or down migrations. AutoMigrate adds columns but never drops or renames them.
- **Breaks when:** Users need controlled schema migrations in production, or performance-
  critical queries. They can still write raw SQL through GORM.
- **Rejected:** database/sql with generated SQL (about double the generator work, per-dialect
  SQL). sqlc (two-step generation, extra tool to install).
- **Lasting:** Yes. Every generated project depends on it.

### D3: Which HTTP framework do generated projects use?

- **Chosen:** gin.
- **Why:** The user's choice: the most popular Go web framework, with binding and validation
  built in.
- **You give up:** Handlers use gin's own `*gin.Context` style, so generated code is tied to gin.
  More dependencies than net/http. Gin's `binding:"required"` treats zero values (`false`, `0`)
  as missing, so required bool and number fields must be generated as pointers.
- **Breaks when:** Users want plain net/http handlers or another router. That would need a
  second set of templates.
- **Rejected:** net/http (no dependency, but validation would have to be generated). chi.
  Fiber (built on fasthttp: incompatible with standard net/http middleware and `httptest`, and
  request values are reused after the handler returns, a trap for code in hook files. Its speed
  advantage disappears when every request waits on Postgres).
- **Lasting:** Yes. Every generated project depends on it.

### D4: How do users add their own code without losing it on re-run?

- **Chosen:** Generated files end in `_gen.go`, carry the DO NOT EDIT marker and are always
  rewritten. Hook files (`<model>_hooks.go`), `routes_custom.go` and `cmd/server/main.go` are
  created once and never overwritten. A manifest records which files the generator owns.
- **Why:** Re-running after a diagram change is the normal workflow, and nobody should lose work.
  The DO NOT EDIT marker is a Go standard that editors and linters understand.
- **You give up:** Logic must fit the hook points, or live in custom routes. Renaming or removing
  a model leaves a hook file that no longer compiles, which the user must delete or fix.
- **Breaks when:** Users need to change generated behaviour that no hook covers. Then add hooks
  or an "eject" option.
- **Rejected:** Embed and override (Go has no virtual dispatch, so overrides silently don't run).
  Refuse unless `--force` (loses edits). Always overwrite.
- **Lasting:** Yes. It defines the file layout every generated project lives with.

### D5: What does the generated REST API look like?

- **Chosen:** One endpoint set per model. Many-to-many as ID lists in the body. Exact-match
  filtering and ordering only on fields listed in the diagram. `limit`/`offset` pagination
  (default 20, max 100) with a `{count, results}` envelope.
- **Why:** Simple to generate and to call, familiar to DRF users, and safe by default: clients
  cannot filter or sort on fields the author did not allow.
- **You give up:** No nested relation endpoints, no rich filters, and `count` costs one extra
  query per list.
- **Breaks when:** Tables get very large (offset pagination and `COUNT(*)` get slow), or clients
  need search.
- **Rejected:** Nested sub-endpoints. All fields filterable by default. No pagination.
- **Lasting:** Yes. API clients of generated projects depend on this shape.

### D6: Which database, and how do tests get one?

- **Chosen:** Postgres only, through GORM's Postgres driver. go-painless's end-to-end test starts a
  throwaway `postgres` container with the `docker` command, or uses `PAINLESS_TEST_POSTGRES` if
  set. Generated projects' tests read `TEST_DATABASE_URL` and skip with a clear message if it is
  unset.
- **Why:** The user dropped SQLite. One database means one behaviour to test and no CGO.
  Using the Docker CLI adds no Go dependency to go-painless or to generated projects.
- **You give up:** Trying a generated project needs a running Postgres. Running go-painless's
  test suite needs Docker (or a URL). Generated tests silently skip if `TEST_DATABASE_URL` is
  forgotten, though the skip message says why.
- **Breaks when:** Contributors or CI have no Docker. They then set `PAINLESS_TEST_POSTGRES`.
- **Rejected:** SQLite + Postgres (the user's choice). testcontainers-go (a heavy dependency in
  every generated project). Env var only for go-painless's own tests (too easy to skip by accident).
- **Lasting:** No for the testing approach. Postgres-only is already covered by D2, and adding
  another database later is template work.

## Acceptance criteria

- AC1: `painless validate -d <file>` on a valid diagram prints `ok` and exits 0. On an invalid one
  it lists every error with file, line and path, exits 1, and writes nothing.
- AC2: `painless generate` on the example shop diagram produces a project where `go build ./...`,
  `go vet ./...` and `go test ./...` (with `TEST_DATABASE_URL` set) all pass with no hand edits.
- AC3: The generated server, given a `DATABASE_URL`, creates its tables in Postgres, and full CRUD
  works for every model over HTTP with the documented status codes and error JSON.
- AC4: List endpoints paginate (default 20, max 100), filter on `filter_fields` only, order on
  `ordering_fields` only (ascending and `-` descending), and return `400` for any other parameter
  or a bad value.
- AC5: Foreign key, one-to-one and many-to-many relations work: IDs are accepted and returned,
  missing IDs give `400`, `on_delete` restrict gives `409`, cascade removes children, and set_null
  clears the field. One-to-one rejects a second link to the same target with `409`.
- AC6: A hook that returns an error stops the request with its status, and code in hook files and
  `routes_custom.go` runs.
- AC7: Re-running `generate` after changing the diagram rewrites `_gen.go` files, keeps the user's
  edits in hook, custom and main files, creates hook files for new models, deletes stale `_gen.go`
  files, and warns about orphaned hook files.
- AC8: `generate` refuses a non-empty folder with no manifest and changes nothing.
- AC9: The generated server exits with a clear message (not a panic, never printing the password)
  when `DATABASE_URL` is unset or Postgres is unreachable. Generated tests skip with a message
  when `TEST_DATABASE_URL` is unset.
- AC10: The repo has a README explaining install, the diagram format with every field type and
  option, the generated layout and hooks, plus `AGENTS.md` and a one-line `CLAUDE.md`.

## Risks

- **Generated code depends on library behaviour** (gin binding, GORM associations and constraint
  errors on Postgres). We notice through the end-to-end test (AC2), which builds and runs
  the generated tests. Fix the templates.
- **The end-to-end test needs network and Docker:** network to download gin and GORM the first
  time, and Docker to start Postgres. Mitigation: it uses `PAINLESS_TEST_POSTGRES` when set, skips
  with a clear message when neither Docker nor the URL is available or `go mod download` fails, and
  the README says so. It always removes the container it started, even when the test fails.
- **goccy/go-yaml is a one-maintainer spare-time project.** If it stalls, the parser sits behind
  one package (`internal/diagram`), so it can be swapped for another YAML library.
- **The YAML format is hard to change after release.** Mitigation: `version: 1` and strict unknown-
  key errors, so new keys can be added later without silently misreading old files.
- **Scope is about twice the original MVP proposal** (gin, M2M, filtering, hooks). Phases let us
  stop and reassess after each one.

## Open questions

- [x] R1: Which pure-Go GORM SQLite driver is actively maintained? No longer needed: the user dropped SQLite support and chose Postgres only. Source: user decision in the planning conversation, 2026-12-24.
- [x] R2: Which Go YAML library is actively maintained and gives line numbers for errors? github.com/goccy/go-yaml: not archived, latest release v1.19.2, README section "Pretty Formatted Errors" says errors "contain extra information on the location of the error from the source YAML document". A strict unknown-key option was not confirmed, so the validator checks unknown keys itself. Source: user-supplied https://github.com/goccy/go-yaml and https://github.com/goccy/go-yaml/releases, read 2026-12-24.
- [ ] R3: What Go module path will go-painless be published under (e.g. github.com/<you>/go-painless)?
