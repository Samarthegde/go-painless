# drf-core: a Django REST framework–style API layer for go-painless

## Scope

- **Kind:** MVP
- **Delivery:** In phases. The user tries the result after each phase:
  1. A read-only API works: the `rest` package, `ModelSerializer` output, `ModelViewSet` list and
     retrieve, the router and API root, DRF-shaped 404/405 errors. (Done.)
  2. Writes and validation: create, update, partial update, destroy; DRF's validation messages
     from the model's `painless` tags; unique checks; one transaction per write. (Done.)
  3. Customising like DRF's class-based views, in DRF's own terms: `class Meta` as a struct tag,
     a `SerializerClass` field, hooks that take a `*rest.Request` and raise errors, `@action` as a
     declaration in the class body, startup checks for misspelled hooks and tags, custom
     serializers, inline `rest.Resource`. (First built with `Meta()` methods, `*rest.Context` and
     returned errors; the user tried it on 2026-12-30, found it read like Go rather than DRF,
     and chose this style instead.)
  4. A Django project layout: each app's `serializers.go`, `views.go` and `urls.go`, the
     project's `urls.go` with `rest.Include`, and `runserver` and `startapp` in manage.go.
  5. Dates and declared fields: a `painless.Date` type in the ORM and DRF's `DateField`, and
     read-only declared serializer fields whose `source` follows foreign keys
     (`source:"assets.asset_number"`).
  6. Pagination, filtering, search and ordering, configured on the viewset as in DRF
     (`filter_backends`, `filterset_fields`, `search_fields`, `ordering`), with minimal `Q`
     objects added to the ORM.
  7. The example shop gets an API in this layout, the README gets a DRF → go-painless table,
     AGENTS.md is updated.

  Authentication and permissions are the next spec, planned right after this one.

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
- It reads like DRF: a serializer and a viewset class per model, `class Meta` options as a
  struct tag with DRF's names, `serializer_class` as a field, methods overridden by name, the
  embedded type for `super()`, and errors raised rather than returned.
- A project is laid out like a Django project: each app has `models.go`, `serializers.go`,
  `views.go` and `urls.go`, and `go run ./cmd/manage runserver` serves it.
- JSON requests and responses match DRF 3.18's status codes, shapes and messages for the cases in
  [tests.md](tests.md), so a DRF frontend works unchanged.
- Everything is standard `net/http`: the router is an `http.Handler`, with no new dependency.

## Non-goals

Deferred to later specs, so nothing is lost:

- Authentication, permissions, throttling, a User model and tokens: the next spec, planned right
  after this one (`authentication_classes`, `permission_classes`, `TokenAuthentication`, DRF's
  401/403 bodies). Until then users wrap the handler in their own middleware, and hooks read
  what it puts in `r.Context()`.
- OpenAPI/Swagger, the browsable HTML API, the OPTIONS metadata response, versioning, content
  negotiation (JSON only: no forms, multipart or XML), translations.
- Nested serializers (`depth`, writable nested), writable declared fields and writable dotted
  `source`, `HyperlinkedModelSerializer` (and with it the serializer Meta's `lookup_field` and
  `extra_kwargs` for `url`), `SerializerMethodField`, reverse relations in serializers.
- django-filter lookups in query parameters (`?price__gte=10`), filtering across relations,
  SearchFilter prefixes (`^`, `=`, `@`, `$`), CursorPagination.
- `GenericViewSet` with composable mixins and `APIView`: a plain `http.HandlerFunc` covers that.
- An adapter package for gin, chi or echo. They mount an `http.Handler` in one line, which the
  README shows.
- Field types beyond what orm-core supports and `painless.Date` (D12), such as `TimeField`,
  `DurationField` and `DecimalField`.
- In the ORM: `Q` objects beyond `Q`, `And`, `Or`, `Not` and `Where` (no `F`, no Q inside
  `Exclude`, no lookups across relations).
- The code generator (go-painless-mvp). `startapp` only writes empty starter files.
- Options one per line (blank `_ rest.Attr` fields in a viewset, a `Meta struct { ... }` block
  in a serializer, a repeated key continuing a list) in place of the one-line tag: to revisit
  once the user has used the one-line tags (2026-12-30). A multi-line tag itself is out, since
  `go vet` and gopls reject newlines in struct tags.

## How it works

**What a user writes**, in Django's layout (the example shop, `examples/shop/`):

```go
// catalog/models.go
type Product struct {
    painless.Model
    Title     string                        `painless:"max_length=200,unique"`
    Body      string                        `painless:"text,blank"`
    InStock   bool                          `painless:"default=true"`
    ListedOn  painless.Date                 `painless:"auto_now_add"` // models.DateField
    CreatedAt time.Time                     `painless:"auto_now_add"`
    Category  painless.ForeignKey[Category] `painless:"on_delete=protect"`
}

// catalog/serializers.go
type ProductSerializer struct {
    rest.ModelSerializer[Product] `fields:"__all__" read_only_fields:"in_stock"`

    // category_name = serializers.CharField(source="category.name", read_only=True)
    CategoryName rest.CharField `source:"category.name" read_only:"true"`
}

// validate_title: return the value to store, or raise a validation error.
func (s *ProductSerializer) ValidateTitle(r *rest.Request, title string) string {
    if title == strings.ToUpper(title) {
        rest.Raise(rest.ValidationError("No shouting."))
    }
    return title
}

// validate: check the whole object.
func (s *ProductSerializer) Validate(r *rest.Request, p *Product) { ... }

// catalog/views.go
type ProductViewSet struct {
    rest.ModelViewSet[Product] `ordering:"-created_at" filterset_fields:"category,in_stock" search_fields:"title,body"`
    SerializerClass ProductSerializer // serializer_class = ProductSerializer
    FilterBackends  struct {          // filter_backends = [DjangoFilterBackend, SearchFilter]
        rest.DjangoFilterBackend
        rest.SearchFilter
    }

    _ rest.Action `action:"Publish" detail:"true" methods:"post"` // @action(detail=True, methods=["post"])
}

func (v *ProductViewSet) GetQueryset(r *rest.Request) rest.QuerySet[Product] {
    return v.ModelViewSet.GetQueryset(r).Filter("in_stock", true) // super().get_queryset()
}

func (v *ProductViewSet) Publish(r *rest.Request) rest.Response {
    p := v.GetObject(r) // self.get_object(): uses the GetQueryset above, raises 404 if missing
    p.InStock = true
    rest.Save(r, p)
    return rest.Response{Data: map[string]string{"status": "published"}}
}

// catalog/urls.go
func URLs(router *rest.Router) {
    router.Register("products", &ProductViewSet{})
    router.Register("tags", rest.Resource[Tag](rest.Allow("GET", "POST")))
}

// urls.go, the project's ROOT_URLCONF
var URLs = rest.URLPatterns(
    rest.Include("api/", catalog.URLs),
)

// settings.go, the project's REST_FRAMEWORK
var RestFramework = rest.Settings{
    DefaultPaginationClass: &rest.PageNumberPagination{PageSize: 20},
    DefaultFilterBackends:  []rest.FilterBackend{rest.DjangoFilterBackend{}, rest.SearchFilter{}, rest.OrderingFilter{}},
}

// cmd/manage/main.go
func main() {
    painless.Manage(
        painless.App("catalog", catalog.Models()...),
        rest.Commands(shop.URLs, shop.RestFramework), // runserver and startapp
    )
}
```

```
$ go run ./cmd/manage runserver
Performing system checks...

System check identified no issues (0 silenced).
Starting development server at http://127.0.0.1:8000/
Quit the server with CONTROL-C.
```

To mount the API in gin, chi or plain `net/http`, `shop.URLs.Handler(db, shop.RestFramework)`
returns an `http.Handler` and every configuration problem at once
(gin: `engine.Any("/api/*path", gin.WrapH(handler))`).

**Class style in Go, in DRF's terms.**
- **`class Meta` is a struct tag** on the embedded type, with DRF's option names; lists are
  comma-separated:
  - serializers: `fields` (`__all__` or names; all when absent), `exclude`, `read_only_fields`,
    `write_only_fields`;
  - viewsets: `lookup_field` (default `id`), `http_method_names` (such as `get,post`, like
    DRF's; all when absent), `filterset_fields`, `search_fields`, `ordering_fields` and
    `ordering` (D9).
- **Class attributes that hold classes are fields**, of the class's type:
  - `SerializerClass ProductSerializer` is `serializer_class`. Without one, every field of the
    model is serialized.
  - `FilterBackends struct{ rest.DjangoFilterBackend; rest.SearchFilter }` is
    `filter_backends`: a struct of embedded backends, in order, standing in for DRF's list.
    Without it, `Settings.DefaultFilterBackends` apply.
  - ``PaginationClass rest.PageNumberPagination `page_size:"50"` `` is `pagination_class`,
    its attributes as tags. Without it, `Settings.DefaultPaginationClass` applies.
- **Declared serializer fields are fields** of the serializer struct, typed by DRF's field class
  with its arguments as tags:
  ``CategoryName rest.CharField `source:"category.name" read_only:"true"` `` (D11). The JSON
  key is the field's snake_case name.
- **Overrides.** Go embedding doesn't dispatch overrides on its own: the embedded type can't see
  the outer type's methods. So `Register` takes a pointer to the user's viewset, finds which hook
  methods it defines, and gives the embedded `ModelViewSet` a reference back to it. Defaults
  then call the overrides (`GetObject` uses the user's `GetQueryset`), and `v.ModelViewSet.X(...)`
  is `super().x(...)`.
  - Viewset hooks: `GetQueryset(r) rest.QuerySet[T]`, `GetSerializer(r) any`,
    `GetObject(r) *T`, `PerformCreate(r, obj)`, `PerformUpdate(r, obj)`,
    `PerformDestroy(r, obj)`.
  - Serializer hooks: `Validate(r, obj)`, and `Validate<Field>(r, value)` returning the value
    to store, for each writable field (the field's Go name). The value has the field's Go type,
    or `[]int64`, the ids, for a many-to-many field.
- **Errors are raised, as in DRF** (D8). `rest.Raise(err)` stops the request like `raise`, with
  `rest.ValidationError(...)`, `rest.FieldError(field, ...)`, `rest.NotFound()` or
  `rest.APIError{Status, Detail}`. `GetObject` raises its own 404. ORM calls return Go errors:
  `rest.Check(err)` raises a non-nil one, `rest.Must(value, err)` returns the value or raises,
  and `rest.Save(r, obj)` and `rest.Delete(r, obj)` save and delete on the request's database.
  The router recovers what is raised. Any other panic is a 500. Raising works only on the
  request's own goroutine.
- **`@action` is a blank field** in the viewset, with the decorator's arguments as tags:
  ``_ rest.Action `action:"Publish" detail:"true" methods:"post"` ``. `action` names the method,
  `func (v *X) Publish(r *rest.Request) rest.Response`. The URL segment is the method's
  snake_case name (`publish`, `mark_sold`). `detail` defaults to false and `methods` to `get`.
- **`*rest.Request`** is one request, like DRF's `request` together with the view's per-request
  attributes. It embeds the `*http.Request` (`r.Context()`, `r.Header`, `r.URL`), and has `Data`
  (the parsed JSON body), `QueryParams`, `DB` (the transaction during writes), `Action` and
  `Kwargs` (the URL's lookup value, keyed by the lookup field). `r.Decode(&v)` reads `Data` into a
  struct of the user's own.
- **Startup checks:** `Handler()` and `runserver` fail with one error listing every problem,
  each naming the type and the field, tag or method:
  - a hook with the wrong signature, and a method that looks like a misspelled hook
    (`PerfromCreate`, `Getqueryset`, `ValidateTitel` for a model with no `Titel` field);
  - an unknown tag key (`fiels` → did you mean `fields`?), and an unknown field name in a tag;
  - a non-string field in `search_fields`, and a many-to-many field in `filterset_fields`,
    `ordering_fields` or `ordering`;
  - a `SerializerClass` that isn't a serializer of the viewset's model, a `FilterBackends`
    member that isn't a filter backend, and a `PaginationClass` that isn't a paginator;
  - a declared field whose `source` doesn't follow foreign keys to a field of the class's type,
    one that isn't `read_only`, and, as in DRF, a declared field missing from an explicit
    `fields` list (`The field 'category_name' was declared on serializer ProductSerializer, but
    has not been included in the 'fields' option.`);
  - an action naming a missing method or one with the wrong signature, and two actions with one
    name;
  - a prefix registered twice.
- One viewset value serves all requests at once, so it must not keep per-request state. Per-
  request data lives in `*rest.Request`.
- `rest.ReadOnlyModelViewSet[T]` serves only list and retrieve. `rest.Resource[T](rest.Allow(...))`
  is a plain `ModelViewSet[T]` configured inline, and `rest.Allow` passed to `Register`
  overrides a viewset's `http_method_names`.

**Project layout and commands** (D10):
- Each app's package has `models.go`, `serializers.go`, `views.go` and `urls.go`. An app's
  `URLs(router *rest.Router)` registers its viewsets.
- The project's `urls.go` is `rest.URLPatterns(rest.Include("api/", catalog.URLs), ...)`.
  Each prefix gets one router and one API root listing every app included under it.
- `rest.Settings` is the project's `REST_FRAMEWORK`: `DefaultPaginationClass`,
  `DefaultFilterBackends`, `NoTrailingSlash` and the logger.
- `painless.Manage` accepts commands as well as apps, and `rest.Commands(urls, settings)` adds:
  - `runserver [addr]` (default `127.0.0.1:8000`): connects to `DATABASE_URL`, runs the startup
    checks and prints Django's lines, warns about unapplied migrations as Django does, then
    serves until interrupted. A configuration problem prints Django's
    `SystemCheckError: System check identified some issues:` with the list, and exits 1.
  - `startapp <name>`: writes `<name>/models.go`, `serializers.go`, `views.go` and `urls.go`,
    starters that compile, and prints the two lines to add to manage.go and urls.go. Like
    Django, it refuses an existing directory (`CommandError: '<path>' already exists`) and an
    invalid name (`CommandError: '<name>' is not a valid app name. Please make sure the name is
    a valid identifier.`).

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
| `POST /api/products/{id}/publish/` | detail action | the handler's `Response`, `200` by default |

The `lookup_field` tag (default `id`) works like DRF's `lookup_field`. A path missing its trailing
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
  - datetimes take ISO 8601;
  - dates (`painless.Date`, DRF's `DateField`) take `YYYY-MM-DD`, and refuse anything else with
    `Date has wrong format. Use one of these formats instead: YYYY-MM-DD.`.

  Output datetimes are ISO 8601 in UTC with `Z`, and microseconds only when they are non-zero,
  as Python prints them. Output dates are `2026-01-02`.
- **Declared fields** (D11) are read-only and take their value from `source`, a path of field
  names that may follow foreign keys (`category.name`, `assets.zone`). A NULL foreign key on the
  way gives `null`, as in DRF. The field classes are `rest.CharField`, `rest.IntegerField`,
  `rest.FloatField`, `rest.BooleanField`, `rest.DateTimeField`, `rest.DateField` and
  `rest.PrimaryKeyRelatedField`, each printing its value as DRF's does (`CharField` with
  Python's `str()`). Without `source`, a declared field reads the model field of its own name.
  With `fields:"__all__"` declared fields come right after `id`, before the model's other
  fields, as DRF's `get_default_field_names` orders them (primary key, declared fields, model
  fields, relations); with an explicit `fields`
  list, they must be in it. Lists load the related rows with `SelectRelated` in the same query,
  never one query per row.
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
- All field errors of one request are reported together. Errors raised by `Validate<Field>` go
  under the field, unless they name fields: those go under the fields they name, where DRF
  would nest them under the hook's field (`{"stock": {"in_stock": [...]}}`), a difference the
  README lists. Errors raised by `Validate` go under `non_field_errors`, unless they name
  fields.
- `rest.Serializer[T]` is an interface (`ToRepresentation(r, obj) any` and `ToInternal(r, obj)`,
  which reads `r.Data`) for hand-written serializers whose JSON shape differs from the model,
  like DRF's plain `Serializer`.

**Writes** run in one `painless.Atomic` transaction each: the save, many-to-many links and the
`Perform*` hook. A hook that fails leaves nothing saved.

**Pagination and filters** follow DRF's semantics, including its lenient parts:
- **Pagination:** none unless configured, in `Settings.DefaultPaginationClass` or a viewset's
  `PaginationClass` field.
  - Both classes return `{"count", "next", "previous", "results"}`, in that order, with absolute
    URLs that keep the other query parameters.
  - `PageNumberPagination` takes `page`, accepts `page=last`, and has an optional
    `PageSizeQueryParam` with `MaxPageSize`. A bad page gives `404 {"detail": "Invalid page."}`.
    The link back to page 1 drops `page`.
  - `LimitOffsetPagination` takes `limit` and `offset`. A bad, zero or negative limit falls back
    to the default, and a limit above `MaxLimit` is capped. A bad or negative offset becomes 0.
- **Filter backends** run in the order of the viewset's `FilterBackends`, or else of
  `Settings.DefaultFilterBackends` (none by default, as in DRF), and read the viewset's tags.
- **`DjangoFilterBackend`:** exact match on `filterset_fields`, foreign keys by id, as
  django-filter's backend does for that list. Unknown parameters and empty values are ignored.
  Values are read as django-filter's form fields read them: a boolean takes `true`, `false`, `1`
  or `0` in any case, and any other value, such as `maybe`, means no filter (its
  `BooleanWidget`); a bad number gives `400 {"stock": ["Enter a number."]}`; a foreign key id
  with no row gives `400 {"category": ["Select a valid choice. That choice is not one of the
  available choices."]}`.
- **`SearchFilter`:** `?search=` is split like DRF: on spaces and commas, with quoted phrases kept
  whole and unquoted. A row matches when every term is in at least one of the `search_fields`
  (case-insensitive; `%` and `_` match literally). This needs OR, so the ORM gains minimal `Q`
  objects (D6).
- **`OrderingFilter`:** `?ordering=-price,title`. Fields not allowed are dropped silently. With no
  `ordering_fields`, any field the serializer outputs is allowed. With no valid field, the
  viewset's `ordering` applies, then the model's `Meta` ordering, then the primary key. The
  `ordering` tag also orders lists when `OrderingFilter` is not in use, standing in for DRF's
  `queryset = ....order_by(...)`.

**Errors** (DRF 3.18 shapes, read from DRF's source, R2):

| Case | Status | Body |
|---|---|---|
| Validation | 400 | `{"title": ["This field is required."], "non_field_errors": [...]}` |
| Validation raised outside a serializer (an action, a `Perform*` hook, `GetQueryset`, a filter) | 400 | `["Closed."]`, the messages as a list, as DRF sends a view's `ValidationError` |
| A `ValidationError` raised without a message | 400 | DRF's `"Invalid input."`, in the shape of where it was raised |
| Empty body on a write | 400 | `{"non_field_errors": ["No data provided"]}` |
| JSON array or other non-object body | 400 | `{"non_field_errors": ["Invalid data. Expected a dictionary, but got list."]}` |
| Malformed JSON | 400 | `{"detail": "JSON parse error - <decoder message>"}` |
| Missing object | 404 | `{"detail": "No Product matches the given query."}` |
| Lookup that can't be the field's type (`/products/abc/`) | 404 | `{"detail": "Not found."}` |
| Wrong method | 405 | `{"detail": "Method \"PATCH\" not allowed."}` |
| Non-JSON content type | 415 | `{"detail": "Unsupported media type \"text/plain\" in request."}` |

Hooks and actions raise errors with `rest.Raise(...)`, such as `rest.ValidationError(...)`,
`rest.NotFound()` or `rest.APIError{Status, Detail}`, like raising DRF exceptions.

**Deliberate differences from DRF**, listed in the README:
- Any other error, including a plain panic or a plain Go error raised by a hook, gives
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
  - `painless.Date`, a date without a time stored in a Postgres `date` column, like Django's
    `DateField`: `default=`, `auto_now`, `auto_now_add`, pointers for NULL, lookups (`exact`,
    `gt`, `gte`, `lt`, `lte`, `range`, `in`), and migrations.
  - `Manage` accepts commands as well as apps, so `rest.Commands` can add `runserver` and
    `startapp`.
- **Dependencies:** only the standard library and pgx (through the ORM).

## Decisions

### D1: What does the API layer build on?

- **Chosen:** go-painless's own ORM and the standard library's `net/http` (Go 1.22+ routing
  patterns). The router is an `http.Handler`. This replaces the draft's gin + GORM.
- **Why:** The ORM already knows each field's rules and Django's names (ADR 0001). gin was chosen
  in the draft for its validator, which the `painless` tags now replace. `net/http` adds no
  dependency, and gin, chi and echo users mount an `http.Handler` in one line.
- **You give up:** gin's helpers inside hooks: they get `*http.Request` through `rest.Request`.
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
  `rest.NewRouter`, `rest.URLPatterns` and the rest; options are tags (D3), not `Meta` types.
  The planning note's spelling `painless.ModelViewSet[T]` becomes `rest.ModelViewSet[T]`.
- **Why:** `painless.Meta` already means a model's Meta. A separate package keeps the names
  Django-like, mirrors Django's separate `rest_framework`, and keeps the ORM package focused.
- **You give up:** Two imports in API code. The ORM must export a little of what was internal
  (field information).
- **Breaks when:** Never on its own. Merging the packages later would break every import.
- **Rejected:** Root package with renamed Meta types (`painless.ViewSetMeta`): one import, but a
  crowded package and non-Django names.
- **Lasting:** Yes. It's every import path in users' API code.

### D3: How are viewsets and serializers customised?

- **Chosen:** Class style in DRF's terms. This was revised on 2026-12-30: the user tried the
  first version, with `Meta()` methods, `*rest.Context` and returned errors, and found it read
  like Go rather than DRF.
  - Embed `rest.ModelViewSet[T]` or `rest.ModelSerializer[T]`. `class Meta` options are a struct
    tag on the embedded type, with DRF's names. `serializer_class` is a `SerializerClass` field.
  - Override hooks by method name, and call the embedded type for `super()`.
  - `@action` is a blank `_ rest.Action` field with the decorator's arguments as tags.
  - `Register` wires the embedded type back to the outer one, and rejects wrong signatures,
    likely misspellings and unknown tag keys at startup.
  - `rest.Resource[T](rest.Allow(...))` covers simple resources inline.
- **Why:** A DRF developer reads it as the class they would write: options where `class Meta`
  would be, attributes as fields, decorators beside the other class attributes. Struct tags are
  also how go-painless models are configured (ADR 0002).
- **You give up:**
  - Tags are strings: a typo is caught at startup, not by the compiler, and editors don't
    complete them.
  - Go can't tag methods, so an action's declaration sits in the struct, not on its method.
  - The wiring is reflection, so a misspelling that isn't close to a hook name is not caught.
  - One viewset value is shared by all requests.
- **Breaks when:** Users want deep hierarchies of shared behaviour (the startup checks see one
  level of hooks), or tag strings grow long, such as `fields` lists of twenty names.
- **Rejected:** `Meta()` methods returning structs (built first; it read like Go, not DRF).
  Function fields on a config struct (no `super()`). Comment directives such as `//rest:action`
  with a code generator (a generate step before every build).
- **Lasting:** Yes. It's the public API shape.

### D4: How do serializers work?

- **Chosen:** `ModelSerializer[T]` driven by the ORM's field information and its struct tag,
  plus a `rest.Serializer[T]` interface for hand-written typed serializers.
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

- **Chosen:** DRF's built-ins with DRF's semantics: `DjangoFilterBackend` (exact, for
  `filterset_fields`), `SearchFilter`, `OrderingFilter`, `PageNumberPagination` and
  `LimitOffsetPagination`, none on unless configured. All are interfaces, so users can write
  their own.
- **Why:** That's what DRF ships. Per-field lookups like `?price__gte=` can be added later
  without breaking anything.
- **You give up:** Range and lookup filters. A forgotten pagination setting returns whole tables,
  as in DRF.
- **Breaks when:** Clients need range filters, or tables get large enough that `COUNT(*)` and
  offsets are slow (CursorPagination later).
- **Rejected:** Opt-in lookups per field (more scope and more cases to test in the MVP).
- **Lasting:** No. Additions are backwards compatible.

### D8: How do hooks and actions report errors?

- **Chosen:** They raise, as DRF code does. `rest.Raise(err)` panics with a value the router
  recovers and answers (400, 404, 409, ...). `GetObject` raises its own 404. `rest.Check`,
  `rest.Must`, `rest.Save` and `rest.Delete` raise the errors of ORM calls. Hooks have no error
  results. A panic not raised this way is a 500, logged with its stack.
- **Why:** The user chose it on 2026-12-30: `if err != nil` after every call was the main thing
  that made the code read like Go. DRF developers write `raise ValidationError(...)` and
  `self.get_object()` without checks.
- **You give up:**
  - Go's convention that errors are values. Go reviewers will find it unusual.
  - A raise in a goroutine the hook starts is not recovered, and crashes the program.
  - A hook's signature doesn't show which calls may stop it.
- **Breaks when:** Hooks start goroutines, or call code that recovers panics itself.
- **Rejected:** Returned errors (built first; explicit but noisy). Both styles at once (two
  signatures for every hook to check and document).
- **Lasting:** Yes. It's every hook's signature.

### D9: Where are filtering, search and ordering declared?

- **Chosen:** On the viewset, as in DRF: `filterset_fields`, `search_fields`,
  `ordering_fields` and `ordering` are tags on the embedded `ModelViewSet`, and
  `filter_backends` and `pagination_class` are the `FilterBackends` and `PaginationClass`
  fields. `Settings.DefaultFilterBackends` and `DefaultPaginationClass` apply when a viewset
  has none. `Handler()` checks the names.
- **Why:** The user's own DRF viewsets configure them there (2026-12-30), and two viewsets of
  one model can filter differently. An earlier round had chosen the model's `Meta`; the user's
  real code showed the viewset was what they meant.
- **You give up:** Filter options repeat on each viewset of a model. A struct of embedded
  backends stands in for DRF's list, which is unusual Go.
- **Breaks when:** Users want one model's filters shared by many viewsets; a shared base
  viewset type can carry the tag.
- **Rejected:** Lists in the model's `painless.Meta` (chosen first, then dropped as above).
  Tags on model fields (`painless:"...,search"`), which mix API options with column options.
  `rest.Filter`, `rest.Search`, `rest.Sort` options (a second way to say the same thing).
- **Lasting:** Yes. It's viewset code users write.

### D10: How is a project laid out and served?

- **Chosen:** Like a Django project.
  - Each app's package has `models.go`, `serializers.go`, `views.go` and `urls.go`.
  - The project's `urls.go` is `rest.URLPatterns(rest.Include(...), ...)`, and `rest.Settings`
    is its `REST_FRAMEWORK`.
  - `painless.Manage` accepts commands, and `rest.Commands(urls, settings)` adds `runserver`
    and `startapp`.
  - `URLPatterns.Handler(db, settings)` gives the `http.Handler` for gin, chi or `net/http`.
- **Why:** The user chose it on 2026-12-30: the files and commands a Django developer already
  knows, and no `main()` to write.
- **You give up:** manage.go imports `rest` in API projects. The files are a convention, not
  enforced. `startapp` writes empty starters; it isn't the code generator.
- **Breaks when:** A server needs more than an address (TLS, timeouts, graceful shutdown
  settings): the project builds its own `http.Server` around `Handler`.
- **Rejected:** A `rest.Run` in a separate `cmd/api` main (one more entry point than Django
  has).
- **Lasting:** Yes. It's how every project starts.

### D11: How are declared serializer fields written?

- **Chosen:** As fields of the serializer struct, typed by DRF's field class (`rest.CharField`,
  `rest.DateField`, ...) with its arguments as tags (`source`, `read_only`). In this spec they
  are read-only, and `source` may follow foreign keys. Lists load what the sources need with
  `SelectRelated`.
- **Why:** The user's serializers flatten related rows this way
  (`CharField(source="assets.asset_number", read_only=True)`), and a field per line reads like
  DRF's class body.
- **You give up:** Writable declared fields and writable nested sources wait for a later spec.
  The JSON key is the Go field's name in snake_case (`AssetNumber` → `asset_number`); a key
  snake_case can't produce, such as `assetNumber`, takes a `name:"assetNumber"` tag.
- **Breaks when:** Users need computed fields (`SerializerMethodField`) or writable flattened
  fields; a hand-written `rest.Serializer[T]` covers them until a later spec.
- **Rejected:** A `fields` map of names to definitions (strings again, and no field types).
  Nested serializers (`depth`), which change the JSON shape rather than flatten it.
- **Lasting:** Yes. It's serializer code users write.

### D12: How does the ORM store dates?

- **Chosen:** A `painless.Date` type (year, month, day) for Postgres `date` columns, with
  Django's `DateField` options (`default=`, `auto_now`, `auto_now_add`), NULL through a pointer,
  the comparison lookups, and migrations. `rest` reads and writes it as DRF's `DateField`.
- **Why:** The user's models have dates (`purchase_date`, `date`), and a `time.Time` would print
  a time and a zone that a date doesn't have.
- **You give up:** Another field type to keep in step across the schema, migrations, lookups,
  scanning and the serializer. No time-zone conversion: a date is the same everywhere.
- **Breaks when:** Users need `TimeField` or `DurationField`; they follow the same pattern.
- **Rejected:** `time.Time` with a `date` tag option (a date that carries a time and zone it
  doesn't have, and a value that changes with the zone it's read in).
- **Lasting:** Yes. It's model code users write, and a column type in their migrations.

## Acceptance criteria

- AC1: `ModelSerializer` outputs and accepts every supported field type: foreign keys as ids,
  many-to-many as id lists, datetimes and dates as DRF prints them. It honours the `fields`,
  `exclude`, `read_only_fields` and `write_only_fields` tags, and lists load many-to-many ids
  without one query per row.
- AC2: Validation matches DRF's messages, shape and input conversion. That covers required,
  blank, null, max_length, wrong types, missing or mistyped related ids, empty many-to-many,
  unique, unique_together, `Validate<Field>` and `Validate`. Every error in one request is
  reported together.
- AC3: `Handler()` and `runserver` return one error listing every configuration problem. That
  covers misspelled or wrongly typed hooks, unknown tag keys, unknown field names in tags or
  options, a non-string search field, a `SerializerClass`, `FilterBackends` member or
  `PaginationClass` of the wrong kind, declared fields with a bad `source` or missing from
  `fields`, actions naming a missing or wrongly typed method, duplicate action names, and a
  duplicate prefix. Each problem names the type and the field, tag or method.
- AC4: `ModelViewSet` serves list, create, retrieve, update, partial_update and destroy at DRF's
  URLs and status codes, with and without the trailing slash, and with a custom `lookup_field`.
  `ReadOnlyModelViewSet` answers writes with 405. The API root lists every prefix.
- AC5: Every row of the error table and every deliberate difference gives its documented status
  and body.
- AC6: Overridden `GetQueryset`, `GetSerializer`, `GetObject` and `Perform*` methods run, and
  `super()` through the embedded type works. Detail and list actions declared with
  `_ rest.Action` run. An error raised by a hook or action gives the matching response, and a
  failing write hook leaves nothing saved.
- AC7: A hand-written `rest.Serializer[T]` works in a viewset in place of `ModelSerializer`.
- AC8: `rest.Resource[T](rest.Allow(...))` serves a resource without a class, and `rest.Allow`
  passed to `Register` overrides a viewset's `http_method_names`.
- AC9: Both pagination classes match DRF's envelope, links and handling of bad parameters. With
  no pagination, the list is a plain array.
- AC10: `DjangoFilterBackend`, `SearchFilter` and `OrderingFilter`, configured on the viewset,
  match DRF's semantics, alone and combined with pagination, and the `ordering` tag orders
  lists. The ORM's `Q`, `And`, `Or`, `Not` and `Where` return the right rows, with values as
  parameters.
- AC11: The example shop serves its catalog as an API in Django's layout (`serializers.go`,
  `views.go`, `urls.go`) with `runserver`. The README (quick start, DRF → go-painless table,
  differences from DRF) works when followed from scratch. AGENTS.md lists the new commands.
- AC12: `runserver` serves the project's `URLPatterns` after the startup checks, warns about
  unapplied migrations, and exits 1 listing the problems when the configuration is wrong.
  `startapp blog` writes four starter files that compile, and refuses an existing directory or
  an invalid name. `rest.Include` serves each app under its prefix, with one API root per
  prefix.
- AC13: Read-only declared fields output the value their `source` reaches through foreign keys,
  `null` past a NULL foreign key, and are ignored in input. A list of them loads the related
  rows in the same query as the list.
- AC14: `painless.Date` fields migrate to `date` columns, save and read back unchanged (NULL
  through a pointer), take `default=`, `auto_now` and `auto_now_add`, filter with the comparison
  lookups, and serialize as DRF's `DateField`.

## Risks

- **The class-style wiring is the most novel part.** Reflection over method sets and the
  back-reference could have edge cases, such as value versus pointer receivers or a user's own
  base type. Phase 3 is where you try it in code before it's frozen, and AC3 and AC6 test the
  cases.
- **Matching DRF exactly is detailed work.** Every message and conversion rule is pinned in
  tests.md from DRF's source, and the tests compare full JSON bodies.
- **A shared viewset value with per-request state would race.** The docs say so, and the Request
  carries per-request data. `go test -race` runs the HTTP tests.
- **The public API is hard to change after release.** Release as v0.x, and use the phases to try
  it in the example shop first.
- **DRF drifts in later versions.** We target 3.18 and say so in the README.

- **Raising is a panic.** It is unusual Go, and a raise outside the request's goroutine crashes
  the program. The docs say so, and tests cover raises from nested calls and inside
  transactions.
- **Phase 3 is rebuilt.** Its tests are rewritten to the new signatures, keeping every case and
  expected body from tests.md.

## Open questions

- [x] R1: What Go module path will go-painless be published under? `github.com/Samarthegde/go-painless`; this API layer is `github.com/Samarthegde/go-painless/rest`. Source: the user's answer in orm-core planning (specs/orm-core/requirements.md R1), 2026-12-24.
- [x] R2: What exactly does DRF 3.18 return and accept for the cases we copy? The messages, conversions and behaviours written in How it works and tests.md, all quoted from source: field messages and conversions (CharField accepts str/int/float and rejects bool with "Not a valid string."; IntegerField strips a trailing `.0` and rejects strings over 1000 characters with "String value too large."; BooleanField TRUE/FALSE values; DateTimeField "Datetime has wrong format. Use one of these formats instead: YYYY-MM-DDThh:mm[:ss[.uuuuuu]][+HH:MM|-HH:MM|Z]." and `+00:00` → `Z`); ModelSerializer kwargs (not editable → read_only; default/blank/null → not required; to-many without blank → allow_empty False, "This list may not be empty."); `get_unique_error_message` uses the model's verbose_name (Django: `camel_case_to_spaces`, so OrderItem → "order item") and the field's verbose_name; "The fields {field_names} must make a unique set." joined with ", "; Django's `get_object_or_404` message "No %s matches the given query." with the class name, while DRF's wrapper turns a TypeError/ValueError lookup into a bare Http404, so "Not found."; an empty body gives data None (`DEFAULT_MISSING_DATA: None`), which `Serializer.errors` turns into `{"non_field_errors": ["No data provided"]}`; a non-dict body gives "Invalid data. Expected a dictionary, but got {datatype}."; "JSON parse error - %s"; the router's lookup pattern `[^/.]+`; SearchFilter's `search_smart_split`, AND of ORs with icontains; OrderingFilter drops invalid fields and defaults to serializer fields; pagination defaults (`page_size_query_param` None, `page=last`, previous-to-page-1 drops `page`, `_positive_int` with strict limit and non-strict offset, key order count/next/previous/results). Source: raw files on GitHub master, read 2026-12-24 in this planning session: django/shortcuts.py, django/utils/text.py, django/db/models/options.py, and rest_framework/{fields,relations,serializers,generics,exceptions,request,routers,parsers,views,validators,filters,pagination,settings}.py, rest_framework/utils/{field_mapping,humanize_datetime}.py. Latest DRF release 3.18.3 (6 Oct 2026), from https://pypi.org/project/djangorestframework/ read during the earlier draft.
