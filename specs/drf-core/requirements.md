# drf-core: a Django REST framework–style API layer for go-painless

## Scope

- **Kind:** MVP
- **Delivery:** In phases. The user tries the result after each phase:
  1. A read-only API works: the `rest` package, `ModelSerializer` output, `ModelViewSet` list and
     retrieve, the router and API root, DRF-shaped 404/405 errors.
  2. Writes and validation: create, update, partial update, destroy; DRF's validation messages
     from the model's `painless` tags; unique checks; one transaction per write.
  3. Customising like DRF's class-based views: overridden methods (`GetQueryset`, `Perform*`,
     `Validate*`), startup checks for misspelled overrides, extra actions, custom serializers,
     inline `rest.Resource` options.
  4. Pagination, filtering, search and ordering, with minimal `Q` objects added to the ORM.
  5. The example shop gets an API, the README gets a DRF → go-painless table, AGENTS.md is updated.

## Why

go-painless is for Django developers moving to Go. orm-core gave them Django's models,
migrations and QuerySets. What they write next is an API, and Go has no Django REST framework
(DRF): teams hand-write the same handlers, validation, error formats, pagination and filtering
for every model, and frontends written against a DRF backend can't be pointed at a Go backend
without changes.

This spec reworks the earlier drf-core draft, which was built on gin and GORM, onto
go-painless's own ORM (ADR 0001). The model information the ORM already has (`max_length`,
`blank`, `null`, `unique`, `verbose_name`, relations) replaces GORM's schema parser and the
validator library; `painless.Atomic` and `IntegrityError` replace GORM's transactions and error
handling. A code generator that writes these APIs from models comes later, as its own spec
([../go-painless-mvp/requirements.md](../go-painless-mvp/requirements.md)).

## Goals

- A CRUD endpoint with validation, pagination, filtering, search and ordering takes one model,
  a few lines of viewset, and one `router.Register` call.
- It feels like DRF's class-based views: embed `rest.ModelViewSet[T]` or
  `rest.ModelSerializer[T]`, put settings in `Meta()`, override methods by name, and call the
  embedded type for `super()`.
- JSON requests and responses match DRF 3.18's status codes, shapes and messages for the cases in
  [tests.md](tests.md), so a DRF frontend works unchanged.
- Everything is standard `net/http`: the router is an `http.Handler`, with no new dependency.

## Non-goals

Deferred to later specs, so nothing is lost:

- Authentication, permissions, throttling, a User model and tokens. Users wrap the handler in
  their own middleware; hooks can read values it puts in `c.Request.Context()`.
- OpenAPI/Swagger, the browsable HTML API, the OPTIONS metadata response, versioning, content
  negotiation (JSON only: no forms, multipart or XML), translations.
- Nested serializers (`depth`, writable nested), `HyperlinkedModelSerializer`,
  `SerializerMethodField`, dotted `source`, reverse relations in serializers.
- django-filter lookups in query parameters (`?price__gte=10`), filtering across relations,
  SearchFilter prefixes (`^`, `=`, `@`, `$`), CursorPagination.
- `GenericViewSet` with composable mixins and `APIView`: a plain `http.HandlerFunc` covers that.
- An adapter package for gin, chi or echo. They mount an `http.Handler` in one line, which the
  README shows.
- Field types beyond what orm-core supports.
- In the ORM: `Q` objects beyond `Q`, `And`, `Or`, `Not` and `Where` (no `F`, no Q inside
  `Exclude`, no lookups across relations).
- The code generator (go-painless-mvp).

## How it works

**What a user writes** (in the example shop, `examples/shop/api/api.go`):

```go
type ProductSerializer struct {
    rest.ModelSerializer[catalog.Product]
}

func (ProductSerializer) Meta() rest.SerializerMeta {
    return rest.SerializerMeta{Fields: rest.AllFields, ReadOnlyFields: []string{"in_stock"}}
}

// validate_title: return the value to store, or rest.ValidationError(...)
func (ProductSerializer) ValidateTitle(c *rest.Context, title string) (string, error) { ... }

// validate: check the whole object
func (ProductSerializer) Validate(c *rest.Context, p *catalog.Product) error { ... }

type ProductViewSet struct {
    rest.ModelViewSet[catalog.Product]
}

func (v *ProductViewSet) Meta() rest.Meta {
    return rest.Meta{
        Serializer:     &ProductSerializer{},
        FilterFields:   []string{"category", "in_stock"},
        SearchFields:   []string{"title", "body"},
        OrderingFields: []string{"price", "created_at"},
        Actions:        []rest.Action{{Name: "publish", Detail: true, Methods: []string{"POST"}, Handler: v.Publish}},
    }
}

func (v *ProductViewSet) GetQueryset(c *rest.Context) *painless.QuerySet[catalog.Product] {
    return v.ModelViewSet.GetQueryset(c).Filter("in_stock", true) // super().get_queryset()
}

func (v *ProductViewSet) Publish(c *rest.Context) (any, error) {
    p, err := v.GetObject(c) // self.get_object(): uses the GetQueryset above, 404 if missing
    ...
}

router := rest.NewRouter(rest.Settings{
    DB:             db,
    Prefix:         "/api",
    Pagination:     &rest.PageNumberPagination{PageSize: 20},
    FilterBackends: []rest.FilterBackend{rest.FieldFilter{}, rest.SearchFilter{}, rest.OrderingFilter{}},
})
router.Register("products", &ProductViewSet{})
router.Register("tags", rest.Resource[catalog.Tag](rest.Allow("GET", "POST"), rest.Search("name")))
handler, err := router.Handler() // every configuration problem at once, like the startup checks
http.ListenAndServe(":8000", handler) // gin: engine.Any("/api/*path", gin.WrapH(handler))
```

**Class style in Go.** Go embedding doesn't dispatch overrides on its own: the embedded type
can't see the outer type's methods. So `Register` takes a pointer to the user's viewset, finds
which hook methods it defines, and gives the embedded `ModelViewSet` a reference back to it.
Defaults then call the overrides (`GetObject` uses the user's `GetQueryset`), and
`v.ModelViewSet.X(...)` is `super().x(...)`.
- Viewset hooks: `Meta`, `GetQueryset`, `GetSerializer`, `GetObject`, `PerformCreate`,
  `PerformUpdate`, `PerformDestroy`.
- Serializer hooks: `Meta`, `Validate`, and `Validate<Field>` for each writable field (the
  field's Go name), whose value has the field's Go type.
- **Startup checks:** a method with a hook's name but the wrong signature, or a method that looks
  like a misspelled hook (`PerfromCreate`, `Getqueryset`, `ValidateTitel` for a model with no
  `Titel` field), makes `Handler()` return an error naming the type, the method and what was
  expected. So do unknown field names in any `Meta` list, a non-string field in `SearchFields`,
  an unsupported field type, and a prefix registered twice.
- One viewset value serves all requests at once, so it must not keep per-request state. Per-
  request data lives in `*rest.Context`: the `Request`, the `DB` (the transaction during writes),
  the `Action` name and the URL lookup value.
- `rest.ReadOnlyModelViewSet[T]` serves only list and retrieve. `rest.Resource[T](options...)`
  is a plain `ModelViewSet[T]` configured inline. The same options (`rest.Allow`,
  `rest.Filter`, `rest.Search`, `rest.Sort`) can be passed to `Register` and override `Meta()`.

**Routes** (DRF's `DefaultRouter`, trailing slash on by default; `Settings.NoTrailingSlash`
removes it):

| Request | Action | Success |
|---|---|---|
| `GET /api/` | API root | `200 {"products": "http://host/api/products/", ...}` |
| `GET /api/products/` | list | `200`: an array, or the pagination envelope |
| `POST /api/products/` | create | `201` with the object |
| `GET /api/products/{id}/` | retrieve | `200` |
| `PUT /api/products/{id}/` | update | `200` |
| `PATCH /api/products/{id}/` | partial_update | `200`; only the fields sent are validated and saved |
| `DELETE /api/products/{id}/` | destroy | `204`, no body |
| `POST /api/products/{id}/publish/` | detail action | what the handler returns, `200` by default |

`Meta.LookupField` (default `id`) works like DRF's `lookup_field`. A path missing its trailing
slash is redirected (`301`) to the one with it, query kept, like Django's `APPEND_SLASH`.

**Serializers.** `ModelSerializer[T]` reads the model's field information from the ORM (a small
exported accessor is added to the `painless` package) and behaves like DRF's
`ModelSerializer`, whose rules were read from DRF's source (R2):
- JSON keys are the field names (`in_stock`). `id` is read-only. So are `auto_now` and
  `auto_now_add` fields (Django marks them not editable).
- A field is required unless it has a `default`, `blank`, or is nullable (a pointer, or a
  `ForeignKey` with `null`). `null` on a non-nullable field gives "This field may not be null.".
  `""` on a string without `blank` gives "This field may not be blank.". `max_length` gives
  "Ensure this field has no more than N characters.".
- Input conversion follows DRF exactly:
  - strings accept numbers (`5` → `"5"`) but not `true`;
  - integers accept `"5"` and `"5.0"` but not `5.5`;
  - floats accept numeric strings, and reject NaN and infinity;
  - booleans accept DRF's words (`"yes"`, `"off"`, `1`, ...);
  - datetimes take ISO 8601.

  Output datetimes are ISO 8601 in UTC with `Z`, and microseconds only when they are non-zero,
  as Python prints them.
- A foreign key reads and writes as the related id (`"category": 3`), a many-to-many as a list of
  ids (`"tags": [1, 2]`), like DRF's `PrimaryKeyRelatedField`.
  - A missing id gives `Invalid pk "99" - object does not exist.`.
  - A wrong type gives `Incorrect type. Expected pk value, received str.`.
  - A many-to-many without `blank` must be a non-empty list ("This list may not be empty.").
  - Lists load many-to-many ids with one extra query per field (the ORM's `PrefetchRelated`),
    never one per row.
- Unique fields and `UniqueTogether` sets are checked before saving, like DRF's validators.
  - A duplicate field gives `product with this title already exists.`, using the model's verbose
    name (`OrderItem` → `order item`) and the field's `verbose_name`.
  - A duplicate set gives `{"non_field_errors": ["The fields category, title must make a unique set."]}`.
  - A race that Postgres catches (`IntegrityError`) gets the same 400.
- All field errors of one request are reported together. `ValidateX` errors go under the
  field. `Validate` errors go under `non_field_errors`, unless they name fields.
- `rest.Serializer[T]` is an interface (`ToInternal`, `ToRepresentation`) for hand-written
  serializers whose JSON shape differs from the model, like DRF's plain `Serializer`.

**Writes** run in one `painless.Atomic` transaction each: the save, many-to-many links and the
`Perform*` hook. A hook that fails leaves nothing saved.

**Pagination and filters** follow DRF's semantics, including its lenient parts:
- **Pagination:** none unless configured.
  - Both classes return `{"count", "next", "previous", "results"}`, in that order, with absolute
    URLs that keep the other query parameters.
  - `PageNumberPagination` takes `page`, accepts `page=last`, and has an optional
    `PageSizeQueryParam` with `MaxPageSize`. A bad page gives `404 {"detail": "Invalid page."}`.
    The link back to page 1 drops `page`.
  - `LimitOffsetPagination` takes `limit` and `offset`. A bad, zero or negative limit falls back
    to the default, and a limit above `MaxLimit` is capped. A bad or negative offset becomes 0.
- **`FieldFilter`:** exact match on `FilterFields`, foreign keys by id. Unknown parameters are
  ignored. A bad value gives `400 {"in_stock": ["Must be a valid boolean."]}`.
- **`SearchFilter`:** `?search=` is split like DRF: on spaces and commas, with quoted phrases kept
  whole and unquoted. A row matches when every term is in at least one `SearchFields` field
  (case-insensitive; `%` and `_` match literally). This needs OR, so the ORM gains minimal `Q`
  objects (D6).
- **`OrderingFilter`:** `?ordering=-price,title`. Fields not allowed are dropped silently. With no
  `OrderingFields`, any field the serializer outputs is allowed. With no valid field, the
  viewset's `Meta.Ordering` applies, then the model's `Meta()` ordering, then the primary key.

**Errors** (DRF 3.18 shapes, read from DRF's source, R2):

| Case | Status | Body |
|---|---|---|
| Validation | 400 | `{"title": ["This field is required."], "non_field_errors": [...]}` |
| Empty body on a write | 400 | `{"non_field_errors": ["No data provided"]}` |
| JSON array or other non-object body | 400 | `{"non_field_errors": ["Invalid data. Expected a dictionary, but got list."]}` |
| Malformed JSON | 400 | `{"detail": "JSON parse error - <decoder message>"}` |
| Missing object | 404 | `{"detail": "No Product matches the given query."}` |
| Lookup that can't be the field's type (`/products/abc/`) | 404 | `{"detail": "Not found."}` |
| Wrong method | 405 | `{"detail": "Method \"PATCH\" not allowed."}` |
| Non-JSON content type | 415 | `{"detail": "Unsupported media type \"text/plain\" in request."}` |

Hooks and actions return errors such as `rest.ValidationError(...)`, `rest.NotFound()` or
`rest.APIError{Status, Detail}`, like raising DRF exceptions.

**Deliberate differences from DRF**, listed in the README:
- Any other error, including a panic or a plain Go error from a hook, gives
  `500 {"detail": "A server error occurred."}`. Internals never appear in the body.
- Deleting a row that a `protect` foreign key still points to gives
  `409 {"detail": "Cannot delete: other objects still refer to it."}`, where DRF crashes with a
  500.
- Lists with no ordering at all are ordered by primary key, so pages are stable.
- Writes run in a transaction (DRF needs `ATOMIC_REQUESTS`).
- The text after "JSON parse error - " is Go's decoder message, not Python's.
- An unknown path under the prefix gives JSON `404 {"detail": "Not found."}`, where Django shows
  an HTML page.
- A whole float prints as `10`, not `10.0`. JSON clients read both as the same number.

**Inside:**
- **The `rest` package** (`github.com/Samarthegde/go-painless/rest`): serializers, viewsets,
  router, pagination, filters and errors.
- **Additions to package `painless`:**
  - `Q`, `And`, `Or`, `Not` and `QuerySet.Where`, built on the existing lookups and parameters.
  - An exported accessor for a model's field information.
- **Dependencies:** only the standard library and pgx (through the ORM).

## Decisions

### D1: What does the API layer build on?

- **Chosen:** go-painless's own ORM and the standard library's `net/http` (Go 1.22+ routing
  patterns). The router is an `http.Handler`. This replaces the draft's gin + GORM.
- **Why:** The ORM already knows each field's rules and Django's names (ADR 0001). gin was chosen
  in the draft for its validator, which the `painless` tags now replace. `net/http` adds no
  dependency, and gin, chi and echo users mount an `http.Handler` in one line.
- **You give up:** gin's helpers inside hooks: they get `*http.Request` through `rest.Context`.
  Middleware must pass data to hooks through the request context. gin's `c.Set` values aren't
  visible unless the middleware also puts them there. A small optional gin helper can bridge
  that later. Path routing and the trailing-slash redirect are ours to write and test.
- **Breaks when:** Users need middleware or routing features `net/http` lacks and want them
  inside the API layer. An adapter package can add that later without breaking the core.
- **Rejected:** gin (adds a dependency to every user's project and ties the library to it).
  net/http plus a gin adapter (two surfaces to test in the MVP).
- **Lasting:** Yes. Every user's API code depends on these types.

### D2: Where does the REST layer live?

- **Chosen:** A subpackage, `rest`: `rest.ModelViewSet[T]`, `rest.ModelSerializer[T]`,
  `rest.Meta`, `rest.SerializerMeta`, `rest.NewRouter`. The planning note's spelling
  `painless.ModelViewSet[T]` becomes `rest.ModelViewSet[T]`.
- **Why:** `painless.Meta` already means a model's Meta. A separate package keeps the names
  Django-like, mirrors Django's separate `rest_framework`, and keeps the ORM package focused.
- **You give up:** Two imports in API code. The ORM must export a little of what was internal
  (field information).
- **Breaks when:** Never on its own. Merging the packages later would break every import.
- **Rejected:** Root package with renamed Meta types (`painless.ViewSetMeta`): one import, but a
  crowded package and non-Django names.
- **Lasting:** Yes. It's every import path in users' API code.

### D3: How are viewsets and serializers customised?

- **Chosen:** Class style, as decided in planning:
  - Embed `rest.ModelViewSet[T]` or `rest.ModelSerializer[T]` and put settings in `Meta()`.
  - Override hooks by method name, and call the embedded type for `super()`.
  - `Register` wires the embedded type back to the outer one, so defaults call the overrides,
    and it rejects wrong signatures and likely misspellings at startup.
  - Inline options (`rest.Resource[T](rest.Allow(...), ...)`) cover simple resources and
    override `Meta()`.
- **Why:** It's how a Django class-based-view developer thinks: subclass, set attributes, override
  `get_queryset`, call `super()`.
- **You give up:**
  - The wiring is reflection, so a misspelling that isn't close to a hook name is not caught.
  - One viewset value is shared by all requests.
  - Hook signatures are checked at startup, not at compile time.
- **Breaks when:** Users want deep hierarchies of shared behaviour. They can embed their own base
  type, but the startup checks only see one level of hooks.
- **Rejected:** Function fields on a config struct (the draft's choice): explicit, but not how
  Django developers write views, and no `super()`.
- **Lasting:** Yes. It's the public API shape.

### D4: How do serializers work?

- **Chosen:** `ModelSerializer[T]` driven by the ORM's field information, plus a
  `rest.Serializer[T]` interface for hand-written typed serializers.
- **Why:** Short by default, like DRF's `ModelSerializer`, with an exit when the JSON shape must
  differ from the table.
- **You give up:** Reflection per request, and two code paths to keep consistent.
- **Breaks when:** Users need computed or nested fields. They use the interface until later specs
  add those.
- **Rejected:** Typed structs only (verbose, unlike DRF). Reflection only (no exit).
- **Lasting:** Yes. It's the core API every user writes against.

### D5: How closely do responses match DRF?

- **Chosen:** Identical status codes, shapes, messages and input conversion to DRF 3.18, as
  read from its source (R2), except for the deliberate differences listed above.
- **Why:** A frontend written for a DRF backend works unchanged, and DRF developers know what to
  expect.
- **You give up:** DRF's awkward parts come along: error lists per field, lenient pagination and
  ordering, `"5"` accepted as an integer.
- **Breaks when:** DRF changes its messages in a later version, or users want their own format. A
  custom exception handler setting can come later.
- **Rejected:** A cleaner format of our own (DRF clients and habits don't carry over).
- **Lasting:** Yes. API clients depend on these exact responses.

### D6: How does search get OR, which the ORM lacks?

- **Chosen:** Minimal Django `Q` objects in the ORM:
  - `painless.Q("title__icontains", "red").Or(painless.Q("body__icontains", "red"))`, plus
    `And`, `Not` and `QuerySet.Where(q)`.
  - They are built on the existing lookups, so values stay parameters.
- **Why:** SearchFilter needs AND of ORs. `Q` is the tool Django developers already know, and
  it is useful on its own.
- **You give up:** A public ORM API to keep stable. orm-core had deferred `Q` objects; this brings
  in the smallest part of them.
- **Breaks when:** Users need `F` expressions, `Q` inside `Exclude`, or lookups across relations.
  A later spec adds them.
- **Rejected:** A search-only `qs.Search` method (a one-off that `Q` would later duplicate). A
  single search field (breaks DRF parity for the common title + body setup).
- **Lasting:** Yes. It's public ORM API.

### D7: Which filtering and pagination features?

- **Chosen:** DRF's built-ins with DRF's semantics: `FieldFilter` (exact), `SearchFilter`,
  `OrderingFilter`, `PageNumberPagination` and `LimitOffsetPagination`, none on unless
  configured. All are interfaces, so users can write their own.
- **Why:** That's what DRF ships. Per-field lookups like `?price__gte=` can be added later
  without breaking anything.
- **You give up:** Range and lookup filters. A forgotten pagination setting returns whole tables,
  as in DRF.
- **Breaks when:** Clients need range filters, or tables get large enough that `COUNT(*)` and
  offsets are slow (CursorPagination later).
- **Rejected:** Opt-in lookups per field (more scope and more cases to test in the MVP).
- **Lasting:** No. Additions are backwards compatible.

## Acceptance criteria

- AC1: `ModelSerializer` outputs and accepts every supported field type: foreign keys as ids,
  many-to-many as id lists, datetimes as DRF prints them. It honours `Fields`, `Exclude`,
  `ReadOnlyFields` and `WriteOnlyFields`, and lists load many-to-many ids without one query per
  row.
- AC2: Validation matches DRF's messages, shape and input conversion. That covers required,
  blank, null, max_length, wrong types, missing or mistyped related ids, empty many-to-many,
  unique, unique_together, `Validate<Field>` and `Validate`. Every error in one request is
  reported together.
- AC3: `router.Handler()` returns one error listing every configuration problem. That covers
  misspelled or wrongly typed hooks, unknown field names in `Meta` lists or options, a non-string
  search field, an unsupported field type, and a duplicate prefix. Each problem names the type
  and the field or method.
- AC4: `ModelViewSet` serves list, create, retrieve, update, partial_update and destroy at DRF's
  URLs and status codes, with and without the trailing slash, and with a custom `LookupField`.
  `ReadOnlyModelViewSet` answers writes with 405. The API root lists every prefix.
- AC5: Every row of the error table and every deliberate difference gives its documented status
  and body.
- AC6: Overridden `GetQueryset`, `GetSerializer`, `GetObject` and `Perform*` methods run, and
  `super()` through the embedded type works. Detail and list actions run. An error from a hook
  gives the matching response, and a failing write hook leaves nothing saved.
- AC7: A hand-written `rest.Serializer[T]` works in a viewset in place of `ModelSerializer`.
- AC8: `rest.Resource[T]` with inline options serves a resource without a class, and options
  passed to `Register` override `Meta()`.
- AC9: Both pagination classes match DRF's envelope, links and handling of bad parameters. With
  no pagination, the list is a plain array.
- AC10: `FieldFilter`, `SearchFilter` and `OrderingFilter` match DRF's semantics, alone and
  combined with pagination. The ORM's `Q`, `And`, `Or`, `Not` and `Where` return the right rows,
  with values as parameters.
- AC11: The example shop serves its catalog as an API. The README (quick start, DRF →
  go-painless table, differences from DRF) works when followed from scratch. AGENTS.md lists the
  new commands.

## Risks

- **The class-style wiring is the most novel part.** Reflection over method sets and the
  back-reference could have edge cases, such as value versus pointer receivers or a user's own
  base type. Phase 3 is where you try it in code before it's frozen, and AC3 and AC6 test the
  cases.
- **Matching DRF exactly is detailed work.** Every message and conversion rule is pinned in
  tests.md from DRF's source, and the tests compare full JSON bodies.
- **A shared viewset value with per-request state would race.** The docs say so, and the Context
  carries per-request data. `go test -race` runs the HTTP tests.
- **The public API is hard to change after release.** Release as v0.x, and use the phases to try
  it in the example shop first.
- **DRF drifts in later versions.** We target 3.18 and say so in the README.

## Open questions

- [x] R1: What Go module path will go-painless be published under? `github.com/Samarthegde/go-painless`; this API layer is `github.com/Samarthegde/go-painless/rest`. Source: the user's answer in orm-core planning (specs/orm-core/requirements.md R1), 2026-12-24.
- [x] R2: What exactly does DRF 3.18 return and accept for the cases we copy? The messages, conversions and behaviours written in How it works and tests.md, all quoted from source: field messages and conversions (CharField accepts str/int/float and rejects bool with "Not a valid string."; IntegerField strips a trailing `.0` and rejects strings over 1000 characters with "String value too large."; BooleanField TRUE/FALSE values; DateTimeField "Datetime has wrong format. Use one of these formats instead: YYYY-MM-DDThh:mm[:ss[.uuuuuu]][+HH:MM|-HH:MM|Z]." and `+00:00` → `Z`); ModelSerializer kwargs (not editable → read_only; default/blank/null → not required; to-many without blank → allow_empty False, "This list may not be empty."); `get_unique_error_message` uses the model's verbose_name (Django: `camel_case_to_spaces`, so OrderItem → "order item") and the field's verbose_name; "The fields {field_names} must make a unique set." joined with ", "; Django's `get_object_or_404` message "No %s matches the given query." with the class name, while DRF's wrapper turns a TypeError/ValueError lookup into a bare Http404, so "Not found."; an empty body gives data None (`DEFAULT_MISSING_DATA: None`), which `Serializer.errors` turns into `{"non_field_errors": ["No data provided"]}`; a non-dict body gives "Invalid data. Expected a dictionary, but got {datatype}."; "JSON parse error - %s"; the router's lookup pattern `[^/.]+`; SearchFilter's `search_smart_split`, AND of ORs with icontains; OrderingFilter drops invalid fields and defaults to serializer fields; pagination defaults (`page_size_query_param` None, `page=last`, previous-to-page-1 drops `page`, `_positive_int` with strict limit and non-strict offset, key order count/next/previous/results). Source: raw files on GitHub master, read 2026-12-24 in this planning session: django/shortcuts.py, django/utils/text.py, django/db/models/options.py, and rest_framework/{fields,relations,serializers,generics,exceptions,request,routers,parsers,views,validators,filters,pagination,settings}.py, rest_framework/utils/{field_mapping,humanize_datetime}.py. Latest DRF release 3.18.3 (6 Oct 2026), from https://pypi.org/project/djangorestframework/ read during the earlier draft.
