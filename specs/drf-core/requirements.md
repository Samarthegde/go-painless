# drf-core: a Django REST framework–style API framework for Go

> **Status: Waiting on [orm-core](../orm-core/requirements.md) (2026-12-24).** Do not accept or
> build this spec as it stands. It will be reworked onto go-painless's own ORM once orm-core is
> done. Decisions made since this draft, to fold in then:
> - GORM is replaced by orm-core (D1). `GetQueryset` returns a `painless.QuerySet[T]`.
> - Serializers and viewsets use **class-style** for Django CBV developers (D4): embed
>   `painless.ModelViewSet[T]` / `ModelSerializer[T]`, put settings in `Meta()`, override methods
>   by name (`PerformCreate`, `GetQueryset`, `ValidateTitle`, `Validate`), and call the embedded
>   type for `super()`. A misspelled or wrongly typed override is an error at `Register`.
> - The router also takes **inline options** for simple resources without a class:
>   `painless.Resource[T](painless.Allow(GET, POST, ...), painless.Filter(...),
>   painless.Search(...), painless.Sort(...))`. Inline options override the class's `Meta()`.
> - Validation reads the model's `painless` tag (`max_length`, `blank`, `verbose_name`, ...),
>   and JSON names default to the snake_case field name. There are no `json`/`validate` tags.

## Scope

- **Kind:** MVP
- **Delivery:** In phases. The user tries the result after each phase:
  1. Foundations: module, Postgres test harness, DRF-shaped errors, `ModelSerializer` and the
     `Serializer` interface.
  2. ViewSets and router: `ModelViewSet`, `ReadOnlyModelViewSet`, `DefaultRouter`, hooks, extra
     actions.
  3. Pagination and filtering: `PageNumberPagination`, `LimitOffsetPagination`, field filter,
     `SearchFilter`, `OrderingFilter`, global settings.
  4. Example `shop` app, README with a DRF → go-painless mapping table, `AGENTS.md` and `CLAUDE.md`.

## Why

Go has no equivalent of Django REST framework (DRF). Go teams building REST APIs on gin + GORM
hand-write the same handlers, validation, error formats, pagination and filtering for every
model. Developers coming from Django miss DRF's few-lines-per-resource style, and frontends
written against DRF backends can't be pointed at a Go backend without changes.

go-painless will be an open source library that brings DRF's concepts (serializers, viewsets,
routers, pagination, filter backends) and DRF's exact JSON responses to Go. A code generator
like django-sage-painless will come later, as a separate spec that emits code using this library
(parked draft: [../go-painless-mvp/requirements.md](../go-painless-mvp/requirements.md)).

## Goals

- A Go library where a CRUD resource with validation, pagination, filtering, search and ordering
  takes one model struct, one serializer and one `router.Register` call.
- JSON requests and responses that match DRF 3.18's shapes and messages, so a DRF frontend works
  unchanged against the cases listed in [tests.md](tests.md).
- Every DRF override point that the MVP needs has a Go equivalent: `get_queryset`,
  `perform_create`/`update`/`destroy`, `get_serializer_class`, `@action`, `validate`,
  `validate_<field>`.

## Non-goals

Deferred to later specs, so nothing is lost:

- Authentication, permissions and throttling classes, plus a User model and token storage. Hooks
  and the `Context` type leave room for them.
- OpenAPI/Swagger schema generation, the browsable HTML API, versioning.
- Content types other than JSON (no form data, multipart, XML).
- Nested serializers (`depth`, writable nested), `HyperlinkedModelSerializer`,
  `SerializerMethodField`, `source="a.b"` dotted fields.
- django-filter lookups (`price__gte`, `__in`, `__icontains`), filtering across relations
  (`category__name`), SearchFilter prefixes (`^`, `=`, `@`, `$`), CursorPagination.
- `GenericViewSet` with composable mixins, `APIView` (plain gin handlers already cover it).
- Field types beyond: strings, ints/uints, floats, bool, `time.Time`, pointers to those
  (nullable), belongs-to foreign keys, many-to-many. No decimal, UUID, JSON, enums or files.
- Databases other than Postgres. Migrations stay GORM AutoMigrate, run by the user's own code.
- The code generator (the parked go-painless-mvp spec).
- Translations of messages (English only).

## How it works

**What a user writes** (the example app in `examples/shop`):

```go
type Product struct {
    painless.Model                          // ID, CreatedAt, UpdatedAt (read-only)
    Title      string   `json:"title" gorm:"uniqueIndex" validate:"required,max=200"`
    Price      float64  `json:"price" validate:"required,gte=0"`
    InStock    bool     `json:"in_stock" gorm:"default:true"`
    Note       *string  `json:"note"`             // pointer = nullable
    CategoryID uint     `json:"-"`
    Category   Category `json:"category" gorm:"constraint:OnDelete:RESTRICT"`
    Tags       []Tag    `json:"tags" gorm:"many2many:product_tags"`
}

var productSerializer = &painless.ModelSerializer[Product]{
    Fields:         painless.AllFields,     // or []string{"id", "title", ...}; Exclude also works
    ReadOnlyFields: []string{"in_stock"},
    FieldValidators: map[string]painless.FieldValidator{   // validate_<field>
        "title": func(c *painless.Context, v any) error { ... },
    },
    Validate: func(c *painless.Context, p *Product) error { ... },  // validate()
}

router := painless.NewDefaultRouter(painless.Settings{
    DB:             db,
    Pagination:     &painless.PageNumberPagination{PageSize: 20},
    FilterBackends: []painless.FilterBackend{painless.FieldFilter{}, painless.SearchFilter{}, painless.OrderingFilter{}},
})
router.Register("products", &painless.ModelViewSet[Product]{
    Serializer:     productSerializer,
    FilterFields:   []string{"category", "in_stock"},
    SearchFields:   []string{"title"},
    OrderingFields: []string{"price", "created_at"},
    Ordering:       []string{"-created_at"},
    GetQueryset:    func(c *painless.Context, q *gorm.DB) *gorm.DB { return q },
    PerformCreate:  func(c *painless.Context, p *Product, save func() error) error { return save() },
    Actions: []painless.Action[Product]{
        {Name: "publish", Detail: true, Methods: []string{"POST"}, Handler: publishProduct},
    },
})
router.Mount(engine.Group("/api"))   // engine is the user's *gin.Engine
```

**Routes** (like DRF's `DefaultRouter`, trailing slash on by default):

| Request | Action | Success |
|---|---|---|
| `GET /api/` | API root | `200 {"products": "http://host/api/products/"}` |
| `GET /api/products/` | list | `200`, an array, or the pagination envelope if pagination is set |
| `POST /api/products/` | create | `201` with the object |
| `GET /api/products/{id}/` | retrieve | `200` |
| `PUT /api/products/{id}/` | update | `200` |
| `PATCH /api/products/{id}/` | partial_update | `200`, only the fields sent are validated and saved |
| `DELETE /api/products/{id}/` | destroy | `204` with no body |
| `POST /api/products/{id}/publish/` | extra action | whatever the handler returns |

`ReadOnlyModelViewSet` registers only list and retrieve, and answers other methods with `405`.
Settings: `TrailingSlash: false` removes the slash. `LookupField` (default `id`) works like DRF's
`lookup_field`.

**Serializers.** `ModelSerializer[T]` uses GORM's schema parser to find columns, primary key,
belongs-to and many-to-many relations. This is Go's equivalent of Django model introspection.
Behaviour follows DRF `ModelSerializer` defaults:

- Keys come from `json` tags. `id`, `created_at` and `updated_at` are always read-only.
- Foreign keys read and write as the related primary key (`"category": 3`), and many-to-many as a
  list of them (`"tags": [1, 2]`), like DRF's `PrimaryKeyRelatedField`.
- `validate` tags (go-playground/validator, which gin already uses) declare rules. `required`,
  `max`/`min` on strings and numbers, and type errors map to DRF's messages. A non-pointer field
  sent as `null` gets "This field may not be null.", and a `required` string sent as `""` gets
  "This field may not be blank.". Other validator tags produce "Invalid value.".
- Unique columns are checked before saving, like DRF's `UniqueValidator`, giving `400` with
  "product with this title already exists." A Postgres unique-violation race is mapped to the
  same `400`.
- The request body is decoded into a key → raw JSON map, not with gin binding. That's how
  "missing" is told apart from "zero" (`false`, `0`), and how PATCH knows which fields were sent.
- A model with an unsupported field type fails at `Register` (startup) with a message naming the
  model and field, unless the field is excluded or a custom `Serializer` is used.
- `Serializer[T]` is an interface (`ToInternal`, `ToRepresentation`) that users implement with
  their own typed structs when the API shape must differ from the table. It's like DRF's plain
  `Serializer`. `ModelSerializer` implements it too, and `GetSerializer` picks one per action.

**Pagination and filters** (DRF semantics, including its lenient parts):

- No pagination unless configured, like DRF. `PageNumberPagination` (`page`, optional
  `page_size` param with `MaxPageSize`) and `LimitOffsetPagination` (`limit`, `offset`,
  `MaxLimit`) return `{"count", "next", "previous", "results"}` with absolute URLs.
- A bad page number gives `404 {"detail": "Invalid page."}`. A bad limit falls back to the
  default, a too-large limit is capped at `MaxLimit`, and a bad offset becomes 0.
- `FieldFilter`: exact match on `FilterFields`, including foreign keys by id. Unknown parameters
  are ignored. A bad value (`in_stock=maybe`) gives `400 {"in_stock": ["Must be a valid boolean."]}`.
- `SearchFilter`: `?search=red shoe` matches when every term appears (case-insensitive
  substring) in at least one of `SearchFields`. Quoted phrases stay together, and `%` and `_` in
  terms are matched literally.
- `OrderingFilter`: `?ordering=-price,title`. Fields not in `OrderingFields` are silently dropped.
  If `OrderingFields` is unset, any readable serializer field is allowed, like DRF. With no valid
  field, the viewset's `Ordering` is used, then the primary key.
- `FilterBackend` and `Pagination` are interfaces, so users can write their own.

**Errors** (DRF 3.18 shapes):

| Case | Status | Body |
|---|---|---|
| Validation | 400 | `{"title": ["This field is required."], "non_field_errors": ["..."]}` |
| Malformed JSON | 400 | `{"detail": "JSON parse error - ..."}` |
| Missing object | 404 | `{"detail": "No Product matches the given query."}` |
| Non-numeric id | 404 | same as missing (Django's URL resolver doesn't match it either) |
| Wrong method | 405 | `{"detail": "Method \"PATCH\" not allowed."}` |
| Non-JSON body | 415 | `{"detail": "Unsupported media type \"text/plain\" in request."}` |
| Missing related pk | 400 | `{"category": ["Invalid pk \"99\" - object does not exist."]}` |

Hooks and actions return errors with `painless.ValidationError{...}`, `painless.NotFound()` or
`painless.APIError{Status, Detail}`, like raising DRF exceptions.

Deliberate differences from DRF, documented in the README:
- Unexpected errors and panics return `500 {"detail": "A server error occurred."}`, never internals.
- Deleting a row that a `RESTRICT` foreign key protects returns `409 {"detail": "..."}`, where
  DRF would crash with a 500.
- Lists without an explicit ordering are ordered by primary key, so pages are stable.
- Create, update and destroy each run in one database transaction, including many-to-many
  links and `Perform*` hooks, so a failing hook leaves nothing half-saved.

**Inside:** package `painless` at the repo root. Its dependencies are gin, GORM, the GORM Postgres
driver and go-playground/validator. Tests run against a real Postgres (see D6).

## Decisions

### D1: What is the framework built on?

- **Chosen:** gin for HTTP, GORM for the database, Postgres only. These carry over from the
  earlier generator planning.
- **Why:** gin is the most popular Go framework, with validation built in. GORM's schema parser
  gives the model introspection DRF gets from Django. One database means one behaviour to match.
- **You give up:** Users must use gin and GORM. No SQLite or MySQL. No plain net/http handlers.
- **Breaks when:** Users want sqlc, another router, or another database. That would need adapters
  behind interfaces.
- **Rejected:** net/http (no built-in validation). Fiber (fasthttp breaks net/http compatibility,
  and request values are unsafe to keep). database/sql or sqlc (no introspection for a
  ModelSerializer).
- **Lasting:** Yes. Every user's code imports gin and GORM types through this library.

### D2: How do serializers work?

- **Chosen:** `ModelSerializer[T]`, driven by reflection over GORM's schema plus `json` and
  `validate` tags, and a `Serializer[T]` interface for hand-written typed serializers.
- **Why:** It's the closest Go gets to DRF's `ModelSerializer` and `Serializer` pair: short by
  default, with an exit when the API shape must differ from the table.
- **You give up:** Mistakes in tags or field lists show up at startup, not at compile time.
  Reflection costs some speed per request. There are two code paths to keep consistent.
- **Breaks when:** Users need features reflection can't express well (computed fields, nested
  writes). They use the typed interface, and later specs add more.
- **Rejected:** Typed structs only (verbose, unlike DRF). Reflection only (no exit).
- **Lasting:** Yes. It's the core API every user writes against.

### D3: How closely do responses match DRF?

- **Chosen:** Identical shapes, status codes and message strings to DRF 3.18 (checked against its
  source, R2), except for the four documented differences above.
- **Why:** A frontend written for a DRF backend works unchanged, and DRF developers already know
  what to expect.
- **You give up:** DRF's awkward parts come along too: error lists per field, lenient pagination
  and ordering, 404 for a non-numeric id. Go validation errors must be translated into DRF text.
- **Breaks when:** DRF changes its messages in a future version, or users want a cleaner custom
  format. A custom exception handler setting can come later.
- **Rejected:** Our own cleaner format (DRF clients and habits don't carry over).
- **Lasting:** Yes. API clients depend on these exact responses.

### D4: How do users customise viewsets without class inheritance?

- **Chosen:** Generic config structs (`ModelViewSet[T]`, `ReadOnlyModelViewSet[T]`) whose optional
  function fields replace DRF's overridable methods: `GetQueryset`, `GetSerializer`,
  `PerformCreate`, `PerformUpdate`, `PerformDestroy`, plus an `Actions` list for `@action`.
  Handlers get a `*painless.Context` that embeds `*gin.Context`, so there's room to add
  `User` later for auth.
- **Why:** Go has no inheritance. Struct embedding looks similar but doesn't dispatch overrides,
  which is a silent bug trap. Function fields are explicit, and any unset field uses the DRF
  default.
- **You give up:** No `super()`: to wrap default behaviour, call the provided `save` function or
  the exported default helpers. The struct gains a field for every new override point.
- **Breaks when:** Users want deep hierarchies of shared viewset behaviour. They can share
  functions or build configs with constructors.
- **Rejected:** Embed-and-override (overrides silently don't run). Interfaces users must fully
  implement (too much boilerplate for the common case).
- **Lasting:** Yes. It's the public API shape.

### D5: Which filtering and pagination features, and how strict?

- **Chosen:** DRF's built-ins with DRF's semantics: exact field filter, `SearchFilter`,
  `OrderingFilter`, `PageNumberPagination`, `LimitOffsetPagination`, no pagination unless
  configured. Pluggable through interfaces.
- **Why:** That's what DRF ships. Lookups like `__gte` come from django-filter and can be added
  without breaking anything.
- **You give up:** Rich lookups. A forgotten pagination setting returns whole tables, as in DRF.
  Bad ordering fields are silently ignored instead of rejected.
- **Breaks when:** Clients need range or relation filters, or tables get large enough that
  `COUNT(*)` and offsets are slow (CursorPagination later).
- **Rejected:** Built-ins plus lookups (more scope and abuse cases for v1).
- **Lasting:** No. Additions are backwards compatible.

### D6: How do tests get a Postgres?

- **Chosen:** Tests start a throwaway `postgres` container with the `docker` command on a free
  port and remove it afterwards, or use `PAINLESS_TEST_POSTGRES` if set. If neither is
  available, database tests skip with a clear message.
- **Why:** No extra Go dependency, and it's the real database users will run.
- **You give up:** Running the full test suite needs Docker or a URL.
- **Breaks when:** CI has no Docker. Set `PAINLESS_TEST_POSTGRES` to a service database.
- **Rejected:** testcontainers-go (a heavy dependency). Env var only (too easy to skip by accident).
- **Lasting:** No.

## Acceptance criteria

- AC1: `ModelSerializer` reads and writes every supported field type, foreign keys as pks and
  many-to-many as pk lists, honouring `Fields`, `Exclude`, `ReadOnlyFields` and `WriteOnlyFields`.
- AC2: Validation errors match DRF's messages and shape for required, blank, null, max/min
  length, min/max value, wrong type, missing related pk, unique, `FieldValidators` and
  `Validate` (`non_field_errors`). All errors in one request are reported together.
- AC3: `Register` fails at startup with a message naming the model and field for an unsupported
  field type, an unknown name in `Fields`, `FilterFields`, `SearchFields` or `OrderingFields`, or
  a duplicate prefix.
- AC4: `ModelViewSet` serves list, create, retrieve, update, partial_update and destroy at DRF's
  URLs and status codes. `ReadOnlyModelViewSet` returns `405` for writes. The API root lists
  every registered prefix.
- AC5: Errors for a missing object, malformed JSON, wrong method, non-JSON content type and
  panics match the error table, including the documented differences.
- AC6: `GetQueryset`, `GetSerializer`, `PerformCreate`, `PerformUpdate`, `PerformDestroy` and
  extra actions (detail and list) run, and an error they return produces the matching response.
  A failing hook leaves nothing saved.
- AC7: A custom `Serializer[T]` with typed structs works in a viewset in place of
  `ModelSerializer`.
- AC8: Both pagination classes match DRF's envelope, next/previous URLs, and invalid-parameter
  behaviour. No pagination setting → a plain array.
- AC9: `FieldFilter`, `SearchFilter` and `OrderingFilter` match the semantics described above,
  alone and combined with pagination.
- AC10: The `examples/shop` app builds and runs against Postgres, and the README (install,
  quick start, DRF → go-painless mapping table, differences from DRF) works when followed from
  scratch. `AGENTS.md` and a one-line `CLAUDE.md` exist.

## Risks

- **Library behaviour** (GORM's schema parser and association handling, gin routing and
  trailing-slash redirects, validator error details) may differ from what the design assumes.
  The integration tests against real Postgres catch this, and the design adapts per phase.
- **The public API is hard to change after release.** Phases let the user try the API in the
  example app before it's frozen. Release as `v0.x` until it has settled.
- **DRF behaviour drifts in later versions.** We target 3.18 and say so in the README.
- **Reflection mistakes surface at startup, not compile time.** `Register` validates everything
  eagerly (AC3), so they appear on the first run, not on the first request.
- **Scope:** a full framework MVP is large. Phases allow stopping and reassessing.

## Open questions

- [ ] R1: What Go module path will go-painless be published under (e.g. github.com/<you>/go-painless)? Users write it in every import.
- [x] R2: What exactly does DRF return for the cases we copy? Latest release is 3.18.3 (6 Oct 2026). Messages: "This field is required.", "This field may not be null.", "This field may not be blank.", "Ensure this field has no more than {max_length} characters.", "Ensure this field has at least {min_length} characters.", "A valid integer is required.", "A valid number is required.", "Must be a valid boolean.", "Ensure this value is less than or equal to {max_value}.", "Ensure this value is greater than or equal to {min_value}.", "Invalid pk \"{pk_value}\" - object does not exist.", "Incorrect type. Expected pk value, received {data_type}.", "Expected a list of items but got type \"{input_type}\".", "Not found.", "Method \"{method}\" not allowed.", "Unsupported media type \"{media_type}\" in request.", "Invalid page."; NON_FIELD_ERRORS_KEY "non_field_errors"; Http404 is converted with its args as detail; LimitOffset falls back to default for invalid limit and caps at max_limit; SearchFilter ANDs terms and ORs fields with icontains; OrderingFilter silently drops invalid fields. Unique message from Django: "%(model_name)s with this %(field_label)s already exists.", model verbose name from camel_case_to_spaces, field label = name with "_" → " ". Not fetched, taken from memory, to be checked during the build against django/shortcuts.py, django/utils/text.py and rest_framework/parsers.py: the "No %s matches the given query." text, lowercasing, and the "JSON parse error - " prefix. Source: https://github.com/encode/django-rest-framework/releases, https://pypi.org/project/djangorestframework/, raw rest_framework/{fields,relations,exceptions,views,validators,pagination,filters,settings}.py and utils/field_mapping.py on master, django/db/models/fields/__init__.py and options.py on main, read 2026-12-24.
