# How we will prove it works

Written before the code, so the tests check what was agreed and not what happened to be built.

Test command: `go test -race ./...`

Quality command: `go vet ./... && test -z "$(gofmt -l .)"`

Both are built into Go, as in orm-core. `-race` catches per-request state kept on a shared viewset.

**Approach.**
- **HTTP-level tests:** most tests build a router over test models, call it with `httptest`
  (Host `example.com`), and compare the status code and the **full JSON body**.
- **Test models:** Category (with a self-referencing parent), Tag and Product, plus one model per
  edge case.
- **Expected bodies** are written by hand from DRF 3.18's source (requirements.md, R2), not
  copied from our output.
- **Database:** tests run on real Postgres through `internal/pgtest`, as in orm-core: a schema
  per test, with tables made by the real migrations. Without Docker or `PAINLESS_TEST_POSTGRES`,
  they skip with a message.
- **Query counts** use the pgx tracer from orm-core's tests.

## AC1: ModelSerializer output and input

- **Check:** POST, then GET, a model with every supported type (string, text, each int size, both
  floats, bool, `time.Time`, `painless.Date`, a pointer of each, a foreign key, a nullable
  foreign key, a many-to-many). Then repeat with the `fields`, `exclude`, `read_only_fields`
  and `write_only_fields` tags.
- **Expect:**
  - Keys are the field names. `"category": 3`, `"parent": null`, `"tags": [1, 2]`.
  - `2026-01-02T03:04:05Z` and `2026-01-02T03:04:05.000123Z`, with microseconds only when
    non-zero. A date is `"2026-01-02"`.
  - A date input of `"2026-1-2"` is accepted as Django's `parse_date` does; `"02/01/2026"`,
    `"2026-01-02T03:04:05"` and `"2026-02-30"` →
    `["Date has wrong format. Use one of these formats instead: YYYY-MM-DD."]`.
  - Excluded fields are absent. Read-only fields sent in input are ignored. Write-only fields
    are accepted and never output. `id`, `created_at` and `updated_at` sent in a POST are
    ignored.
  - A list of 20 products with tags takes the same number of queries as a list of 2.
- **Who checks:** Automated
- **Edge cases:**
  - A pointer sent as `null` is stored as NULL and output as `null`.
  - A `blank` many-to-many sent as `[]` outputs `"tags": []`, never `null`.
  - Duplicate ids `[1, 1]` are stored once.
  - Output is UTF-8 with `<`, `>` and `&` unescaped, as DRF's JSONRenderer writes them.

## AC2: validation matches DRF

- **Check:** Table-driven HTTP tests: one request per case, comparing the full body.
- **Expect:** these exact strings:
  - **Required, null, blank:**
    - missing required → `{"title": ["This field is required."]}`
    - `null` on a non-pointer → `["This field may not be null."]`
    - `""` without `blank` → `["This field may not be blank."]`
    - `""` with `blank` → accepted
  - **Length:** 201 characters with `max_length=200` →
    `["Ensure this field has no more than 200 characters."]`.
  - **Strings:** `"title": 5` → stored as `"5"`. `"title": true` → `["Not a valid string."]`.
  - **Integers:**
    - `"stock": "5"` → 5, and `"5.0"` → 5
    - `5.5` and `"abc"` → `["A valid integer is required."]`
    - a 1001-character string → `["String value too large."]`
  - **Floats:** `"price": "abc"` → `["A valid number is required."]`. `"price": "12.5"` → 12.5.
  - **Booleans:** `"in_stock": "yes"` → true, and `"off"` → false. `"maybe"` →
    `["Must be a valid boolean."]`.
  - **Datetimes:** `"published_at": "soon"` → `["Datetime has wrong format. Use one of these formats instead: YYYY-MM-DDThh:mm[:ss[.uuuuuu]][+HH:MM|-HH:MM|Z]."]`.
  - **Related ids:**
    - `"category": 99` → `["Invalid pk \"99\" - object does not exist."]`
    - `"category": "x"` → `["Incorrect type. Expected pk value, received str."]`
    - `"tags": 5` → `["Expected a list of items but got type \"int\"."]`
    - `"tags": []` without `blank` → `["This list may not be empty."]`
  - **Unique:**
    - a duplicate title → `{"title": ["product with this title already exists."]}`
    - on model `OrderItem` → `order item with this ... already exists.`
    - a field with `verbose_name=product title` → `product with this product title already exists.`
    - a duplicate `UniqueTogether` → `{"non_field_errors": ["The fields category, title must make a unique set."]}`
  - **Hooks:** `ValidateTitle` raising `rest.ValidationError("No shouting.")` →
    `{"title": ["No shouting."]}`, and the value it returns is what gets stored. `Validate`
    raising `rest.ValidationError("Sold out.")` → `{"non_field_errors": ["Sold out."]}`, and
    raising one that names a field (`rest.FieldError("price", "Too low.")`) →
    `{"price": ["Too low."]}`.
- **Who checks:** Automated
- **Edge cases:**
  - Three invalid fields in one request → all three keys present.
  - A required `bool` sent as `false` and a required int as `0` → accepted.
  - Unknown JSON keys → ignored.
  - Two concurrent creates with the same unique title → one `201`, one `400` with the unique
    message, never a `500`.
  - An update keeping its own unique title → no unique error.

## AC3: configuration problems are reported at startup

- **Check:** Unit tests registering broken viewsets and serializers, then calling `Handler()`.
  No database needed.
- **Expect:** One error listing every problem, each naming the type and the method, tag or field.
  - **Misspellings:** `PerfromCreate` and `Getqueryset` → "looks like a misspelling of
    PerformCreate" (or `GetQueryset`). `ValidateTitel` → "Product has no field Titel".
  - **Wrong signature:** `PerformCreate(r *rest.Request) error` → shows the expected signature,
    `func(*rest.Request, *Product)`.
  - **Tags:** an unknown key such as `fiels` → "did you mean fields?". An unknown name in
    `fields`, `exclude`, `read_only_fields`, `write_only_fields` or `lookup_field`, and an
    unknown method in `http_method_names` or `rest.Allow`.
  - **SerializerClass and friends:** a `SerializerClass` that isn't a serializer, one of
    another model, a `FilterBackends` member that isn't a filter backend, and a
    `PaginationClass` that isn't a paginator.
  - **Filter tags:** an unknown name in `filterset_fields`, `search_fields`, `ordering_fields`
    or `ordering`, a non-string field in `search_fields`, and a many-to-many field in
    `filterset_fields`, `ordering_fields` or `ordering`.
  - **Declared fields:** a `source` naming no field (`category.nmae`), one that passes through a
    field that isn't a foreign key (`title.length`), a field class that doesn't match the
    field it reaches (`rest.IntegerField` on `category.name`), a declared field without
    `read_only:"true"`, and, with an explicit `fields` list that leaves it out, DRF's
    `The field 'category_name' was declared on serializer ProductSerializer, but has not been
    included in the 'fields' option.`.
  - **Actions:** `_ rest.Action` naming a method the viewset lacks, a method with the wrong
    signature, `detail:"maybe"`, an unknown method in `methods`, two actions with one name.
  - **Routes:** a prefix registered twice.
- **Who checks:** Automated
- **Edge cases:**
  - Four problems across two viewsets → all four reported.
  - A valid configuration → no error.
  - Hooks with value receivers and with pointer receivers both work.
  - A helper method such as `PriceWithTax` → not flagged.

## AC4: routes and status codes

- **Check:** HTTP tests for every action on `ModelViewSet` and `ReadOnlyModelViewSet`, with the
  trailing slash on and off, and with `lookup_field:"slug"`.
- **Expect:**
  - **The six actions:** list `200` (an array), create `201` with the object, retrieve `200`,
    PUT `200`, PATCH `200` changing only the sent fields, DELETE `204` with an empty body.
  - **Read-only viewsets:** a write gets `405` with `Method "POST" not allowed.`.
  - **API root:** `GET /api/` → `{"products": "http://example.com/api/products/", "tags": "http://example.com/api/tags/"}`.
  - **Trailing slash:** `GET /api/products` → `301` to `/api/products/`, query kept. With
    `NoTrailingSlash`, `/api/products` works directly.
- **Who checks:** Automated
- **Edge cases:**
  - PUT missing a required field → `400`, while PATCH missing it → `200`.
  - PATCH `{}` → `200`, unchanged.
  - PATCH `"tags": []` on a `blank` many-to-many → links cleared.
  - PUT to a missing id → `404`, nothing created.
  - HEAD on list → `200` with no body.

## AC5: errors and deliberate differences

- **Check:** HTTP tests for each row of the error table and each deliberate difference in
  requirements.md.
- **Expect:**
  - **Request body:**
    - POST with an empty body → `400 {"non_field_errors": ["No data provided"]}`
    - body `[]` → `400 {"non_field_errors": ["Invalid data. Expected a dictionary, but got list."]}`
    - body `{"title":` → `400` with a `detail` starting `JSON parse error - `
    - `Content-Type: text/plain` → `415 {"detail": "Unsupported media type \"text/plain\" in request."}`
  - **Lookups:** a missing id → `404 {"detail": "No Product matches the given query."}`.
    `/api/products/abc/` → `404 {"detail": "Not found."}`.
  - **Methods:** `PATCH` on a list URL → `405 {"detail": "Method \"PATCH\" not allowed."}`.
  - **Server errors:** a hook that panics with a plain value, and one that raises a plain Go
    error with `rest.Check`, both give `500 {"detail": "A server error occurred."}`, with no
    stack trace or SQL in the body.
  - **Protected rows:** deleting a category that a product protects →
    `409 {"detail": "Cannot delete: other objects still refer to it."}`, and the row still exists.
  - **Unknown paths:** `/api/nothing/` → `404 {"detail": "Not found."}`.
- **Who checks:** Automated
- **Edge cases:**
  - `Content-Type: application/json; charset=utf-8` → accepted.
  - A SQL-looking lookup value (`/api/products/1;DROP/`) → `404`, and the table still exists.

## AC6: overridden hooks and extra actions

- **Check:** HTTP tests with a viewset overriding each hook.
- **Expect:**
  - **`GetQueryset`:** returning `v.ModelViewSet.GetQueryset(r).Filter("in_stock", true)` hides
    other rows from list *and* retrieve (`404`).
  - **`GetSerializer`:** returning a different serializer for the `list` action → list uses it.
  - **`PerformCreate`:** setting a field and then calling `v.ModelViewSet.PerformCreate` → the
    field is stored.
  - **`PerformDestroy`:** raising `rest.APIError{Status: 403, Detail: "Not yours."}` →
    `403 {"detail": "Not yours."}`, and the row still exists.
  - **`GetObject`:** an override is used by retrieve and by a detail action calling
    `v.GetObject(r)`.
  - **Detail action:** declared with
    ``_ rest.Action `action:"Publish" detail:"true" methods:"post"` ``,
    `POST /api/products/{id}/publish/` returns its `Response` with `200`, and gives `404` for a
    missing id.
  - **List action:** `GET /api/products/featured/` works (`methods` defaults to `get`), and an
    action returning `rest.Response{Status: 202, ...}` gives `202`.
  - **Request:** hooks see `r.Data`, `r.QueryParams`, `r.Action` and `r.Kwargs`, and
    `r.Decode(&v)` fills a struct from the body.
- **Who checks:** Automated
- **Edge cases:**
  - `PerformCreate` failing after many-to-many links were set → no product row and no join rows.
  - The list action `featured` owns `/api/products/featured/`, as DRF's router orders routes,
    while the object whose slug is `featured` keeps its detail actions
    (`/api/products/featured/publish/`).
  - Hooks use `r.DB`, which is the transaction during writes.
  - A raise from a helper function the hook calls is answered the same way.
  - `rest.ValidationError("Closed.")` raised from `PerformCreate` or an action → `400 ["Closed."]`
    (a list, as DRF sends a view's error), while raised from the serializer's `Validate` →
    `{"non_field_errors": ["Closed."]}`; nothing is saved by the create (actions run outside a
    transaction, so an action's own writes are its to wrap).
  - `rest.ValidationError()` with no message → DRF's `"Invalid input."`: `{"title": ["Invalid
    input."]}` from `ValidateTitle`, `{"non_field_errors": ["Invalid input."]}` from `Validate`,
    `["Invalid input."]` from `PerformCreate`.
  - `rest.Must(value, nil)` returns the value; `rest.Check(nil)` does nothing.

## AC7: hand-written Serializer

- **Check:** A viewset whose `SerializerClass` is a `rest.Serializer[Product]` with its own input
  and output structs, reading input with `r.Decode`. Its output renames `title` to `name` and
  adds a computed `display_price`.
- **Expect:** Create and retrieve use the custom shapes, and the `rest.ValidationError`s it
  raises come back in DRF format.
- **Who checks:** Automated
- **Edge cases:** A plain Go error it raises with `rest.Check` → `500` with the generic detail.

## AC8: inline Resource and Allow

- **Check:** `rest.Resource[Tag](rest.Allow("GET"))`, and
  `Register("products", &ProductViewSet{}, rest.Allow("GET"))` on a viewset tagged
  `http_method_names:"get,post,delete"`.
- **Expect:** The tag resource lists and retrieves, and answers POST with `405`. The products
  answer only GET: POST and DELETE get `405`. Without the option, the tag's methods apply.
- **Who checks:** Automated
- **Edge cases:** `rest.Allow("FETCH")` → a startup error naming `FETCH`.

## AC9: pagination

- **Check:** 45 products, queried with each pagination class, set in
  `Settings.DefaultPaginationClass` and in a viewset's `PaginationClass` field (with
  `page_size:"10"`), which wins.
- **Expect:**
  - **PageNumber** (`PageSize: 20`):
    - page 1 → `{"count": 45, "next": "http://example.com/api/products/?page=2", "previous": null, "results": [20 items]}`, keys in that order
    - page 2's `previous` → `http://example.com/api/products/`, without `page`
    - page 3 → 5 results and `next: null`
    - `page=last` → page 3
    - `page=4` or `page=abc` → `404 {"detail": "Invalid page."}`
    - with `PageSizeQueryParam: "page_size"` and `MaxPageSize: 30`: `page_size=50` → 30 results,
      and `page_size=0` → 20
  - **LimitOffset** (`DefaultLimit: 20`, `MaxLimit: 30`):
    - `limit=10&offset=40` → 5 results and `next: null`
    - `limit=500` → 30 results
    - `limit=abc`, `limit=0` and `limit=-1` → 20 results
    - `offset=-3` → 0
    - from `offset=10&limit=10`, `previous` → `http://example.com/api/products/?limit=10`, without
      `offset`
  - **No pagination:** a plain array of all 45.
- **Who checks:** Automated
- **Edge cases:** An empty table → `count: 0, results: []`. `next` and `previous` keep the other
  query parameters (filters, search, ordering).

## AC10: filtering, search, ordering, and Q objects

- **Check:** A fixed dataset of products served by a viewset tagged with `filterset_fields`,
  `search_fields`, `ordering_fields` and `ordering`, with its `FilterBackends` field and with
  `Settings.DefaultFilterBackends`, then queries. Unit tests for `Q` on the ORM's test data.
- **Expect:**
  - **DjangoFilterBackend:**
    - `?in_stock=true` → only in-stock products
    - `?category=2` → only category 2
    - `?in_stock=maybe` → ignored, like django-filter's `BooleanWidget` (`?in_stock=FALSE` and
      `?in_stock=0` filter; `?in_stock=yes` is ignored too)
    - `?stock=abc` → `400 {"stock": ["Enter a number."]}`
    - `?category=999` → `400 {"category": ["Select a valid choice. That choice is not one of the
      available choices."]}`
    - `?colour=red` → ignored
  - **SearchFilter:**
    - `?search=red shoe` → rows where both words appear, each in title or body
    - `?search="red shoe"` → the phrase
    - `?search=red,shoe` → the same as `red shoe`
    - `?search=50%` → only a literal `%`
  - **OrderingFilter:**
    - `?ordering=-price,title` → that order
    - `?ordering=secret` → ignored, so the viewset's `ordering`, then the model's Meta
      ordering, then the primary key
    - on a viewset with no `ordering_fields`, `?ordering=title` works, but a write-only field
      is ignored
  - **The `ordering` tag** orders a list on its own, with no `OrderingFilter` in use, and loses
    to the user's own `OrderBy` in `GetQueryset`.
  - **Backends:** a viewset's `FilterBackends` replaces `Settings.DefaultFilterBackends`, and
    only the listed backends run (a viewset with only `SearchFilter` ignores `?in_stock=`).
  - **`Q` objects:** `Where(Q(a).Or(Q(b)))`, `And`, `Not`, and nesting return exactly the expected
    rows. `Not` keeps rows where the column is NULL, matching `Exclude`.
- **Who checks:** Automated
- **Edge cases:**
  - All three filters combined with pagination → `count` reflects the filtered set.
  - `?search=` (empty) → no filtering.
  - `?search='; DROP TABLE catalog_product; --` → treated as text, and the table still exists.
  - An unknown lookup inside `Q` → the ORM's usual error.

## AC11: example app and docs

- **Check:** The automated part: `go build ./examples/...` and a smoke test that runs the shop's
  API against the test Postgres (create, list with pagination, search, a validation error).
  Then you follow the README's API quick start from scratch, in the shop folder from orm-core:
  `startapp`, models, serializers, views, urls, `makemigrations`, `migrate`, `runserver`.
- **Expect:** The API serves the catalog from `catalog/serializers.go`, `views.go` and
  `urls.go`, and the README steps work as written. The DRF → go-painless table covers
  serializers, viewsets, routers, `urls.py`/`include`, `runserver`/`startapp`, hooks, actions,
  pagination, filters and errors. The differences from DRF are listed. AGENTS.md lists only
  commands that were run.
- **Who checks:** By you (the build and smoke test are also automated)
- **Edge cases:** None. This is a reading and trying check.

## AC12: runserver, startapp and Include

- **Check:** Tests that run the manage commands in-process (as orm-core's manage tests do) on a
  temporary directory and the test Postgres, plus HTTP tests of `URLPatterns`.
- **Expect:**
  - **runserver:** with a free address, it prints `Performing system checks...`, `System check
    identified no issues (0 silenced).`, `Starting development server at http://127.0.0.1:<port>/`
    and `Quit the server with CONTROL-C.`, then serves the API until its context is cancelled.
    With an unapplied migration it also prints Django's warning, `You have 1 unapplied
    migration(s). Your project may not work properly until you apply the migrations for app(s):
    catalog.` and `Run 'go run ./cmd/manage migrate' to apply them.`. With a misconfigured
    viewset it prints `SystemCheckError: System check identified some issues:` and the
    problems, and exits 1 without serving. Without `DATABASE_URL`, it says so and exits 1.
  - **startapp:** `startapp blog` writes `blog/models.go`, `serializers.go`, `views.go` and
    `urls.go`, which compile in a temporary module (as the migration e2e tests compile generated
    files), and prints the lines to add to manage.go and urls.go. An existing `blog` →
    `CommandError: '<path>/blog' already exists` and exit 1; `startapp Blog-2` →
    `CommandError: 'Blog-2' is not a valid app name. Please make sure the name is a valid
    identifier.` and exit 1.
  - **Include:** `rest.URLPatterns(rest.Include("api/", catalog.URLs), rest.Include("api/", blog.URLs),
    rest.Include("v2/", catalog.URLs))` serves `/api/products/`, `/api/posts/` and
    `/v2/products/`; `GET /api/` lists products and posts, and `GET /v2/` lists products.
- **Who checks:** Automated
- **Edge cases:**
  - `runserver 0.0.0.0:9000` listens there; an address already in use → Django's
    `Error: That port is already in use.` and exit 1.
  - `manage help` lists runserver and startapp only when `rest.Commands` is given.

## AC13: read-only declared fields with dotted source

- **Check:** HTTP tests with a serializer declaring
  ``CategoryName rest.CharField `source:"category.name" read_only:"true"` ``,
  ``ParentName rest.CharField `source:"category.parent.name" read_only:"true"` ``, a
  `rest.IntegerField` over an integer through a foreign key, a `rest.DateField`, and a
  `rest.CharField` over a number, with the pgx query counter.
- **Expect:**
  - Retrieve and list output `"category_name": "Lamps"` and `"parent_name": "Furniture"`, right
    after `id` and before the model's other fields with `fields:"__all__"` (DRF's order: primary
    key, declared fields, model fields, relations), or in the order of an explicit `fields`
    list.
  - A category with no parent → `"parent_name": null`.
  - A `CharField` over a number prints it as Python's `str()` does (`25` → `"25"`).
  - `category_name` sent in a POST or PATCH is ignored, and the write's response includes it.
  - A list of 20 products takes the same number of queries as a list of 2.
- **Who checks:** Automated
- **Edge cases:**
  - A declared field with no `source` reads the model field of its own name.
  - A `name:"categoryName"` tag sets the JSON key.

## AC14: painless.Date in the ORM

- **Check:** ORM tests on a model with `painless.Date`, `*painless.Date`, `default=2026-01-01`,
  `auto_now` and `auto_now_add` dates, plus migration tests.
- **Expect:**
  - `makemigrations` writes `date` columns (`migrate.Date` in the migration file),
    `sqlmigrate` shows `date`, and the migration applies.
  - Save then Get returns the same date; a nil pointer stores NULL; `New` fills the default;
    `auto_now_add` sets today on insert and `auto_now` on every save, in UTC.
  - `Filter("listed_on__gte", painless.Date{...})`, `__lt`, `__range` and `__in` return exactly
    the expected rows; a `time.Time` or a string for a date field → the ORM's usual type error.
  - `painless.ParseDate("2026-01-02")` and `Date.String()` round-trip, and an invalid date
    (`2026-02-30`) is an error.
- **Who checks:** Automated
- **Edge cases:**
  - A `default=` that isn't a date (`default=soon`) → a startup error from `painless.Setup`.
  - Changing a field from `time.Time` to `painless.Date` → `makemigrations` writes an
    `AlterField`.
