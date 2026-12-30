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
  floats, bool, `time.Time`, a pointer of each, a foreign key, a nullable foreign key, a
  many-to-many). Then repeat with `Fields`, `Exclude`, `ReadOnlyFields` and `WriteOnlyFields`.
- **Expect:**
  - Keys are the field names. `"category": 3`, `"parent": null`, `"tags": [1, 2]`.
  - `2026-01-02T03:04:05Z` and `2026-01-02T03:04:05.000123Z`, with microseconds only when
    non-zero.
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
  - **Hooks:** `ValidateTitle` returning `rest.ValidationError("No shouting.")` →
    `{"title": ["No shouting."]}`, and its returned value is what gets stored. `Validate`
    returning `rest.ValidationError("Sold out.")` → `{"non_field_errors": ["Sold out."]}`, and
    one naming a field (`rest.FieldError("price", "Too low.")`) → `{"price": ["Too low."]}`.
- **Who checks:** Automated
- **Edge cases:**
  - Three invalid fields in one request → all three keys present.
  - A required `bool` sent as `false` and a required int as `0` → accepted.
  - Unknown JSON keys → ignored.
  - Two concurrent creates with the same unique title → one `201`, one `400` with the unique
    message, never a `500`.
  - An update keeping its own unique title → no unique error.

## AC3: configuration problems are reported at startup

- **Check:** Unit tests registering broken viewsets and serializers, then calling `Handler()`. No
  database needed.
- **Expect:** One error listing every problem, each naming the type and the method or field.
  - **Misspellings:** `PerfromCreate` and `Getqueryset` → "looks like a misspelling of
    PerformCreate" (or `GetQueryset`). `ValidateTitel` → "Product has no field Titel".
  - **Wrong signature:** `PerformCreate(c *rest.Context) error` → shows the expected signature.
  - **Unknown names:** an unknown name in `Fields`, `Exclude`, `ReadOnlyFields`,
    `WriteOnlyFields`, `FilterFields`, `SearchFields`, `OrderingFields`, or an inline option.
  - **Wrong field type:** a non-string field in `SearchFields`.
  - **Routes:** a prefix registered twice. An action named like another action.
- **Who checks:** Automated
- **Edge cases:**
  - Four problems across two viewsets → all four reported.
  - A valid configuration → no error.
  - Hooks with value receivers and with pointer receivers both work.
  - A helper method such as `PriceWithTax` → not flagged.

## AC4: routes and status codes

- **Check:** HTTP tests for every action on `ModelViewSet` and `ReadOnlyModelViewSet`, with the
  trailing slash on and off, and with `LookupField: "slug"`.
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
  - **Server errors:** a hook that panics, and one that returns a plain Go error, both give
    `500 {"detail": "A server error occurred."}`, with no stack trace or SQL in the body.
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
  - **`GetQueryset`:** returning `v.ModelViewSet.GetQueryset(c).Filter("in_stock", true)` hides
    other rows from list *and* retrieve (`404`).
  - **`GetSerializer`:** returning a different serializer for the `list` action → list uses it.
  - **`PerformCreate`:** setting a field and then calling `v.ModelViewSet.PerformCreate` → the
    field is stored.
  - **`PerformDestroy`:** returning `rest.APIError{Status: 403, Detail: "Not yours."}` →
    `403 {"detail": "Not yours."}`, and the row still exists.
  - **`GetObject`:** an override is used by retrieve and by a detail action calling
    `v.GetObject(c)`.
  - **Detail action:** `POST /api/products/{id}/publish/` returns its result with `200`, and gives
    `404` for a missing id.
  - **List action:** `GET /api/products/featured/` works, and an action returning
    `rest.Response{Status: 202, ...}` gives `202`.
- **Who checks:** Automated
- **Edge cases:**
  - `PerformCreate` failing after many-to-many links were set → no product row and no join rows.
  - An action named `featured` doesn't shadow retrieving an object whose slug is `featured` on a
    detail URL.
  - Hooks use `c.DB`, which is the transaction during writes.

## AC7: hand-written Serializer

- **Check:** A viewset uses a `rest.Serializer[Product]` with its own input and output structs.
  Its output renames `title` to `name` and adds a computed `display_price`.
- **Expect:** Create and retrieve use the custom shapes, and its `rest.ValidationError`s come back
  in DRF format.
- **Who checks:** Automated
- **Edge cases:** A plain Go error from it → `500` with the generic detail.

## AC8: inline Resource options

- **Check:** `rest.Resource[Tag](rest.Allow("GET"), rest.Search("name"), rest.Sort("name"))`, and
  `Register("products", &ProductViewSet{}, rest.Search("body"))` on a viewset whose `Meta()`
  searches `title`.
- **Expect:** The tag resource lists, retrieves and searches, and answers POST with `405`. The
  product search uses `body` only.
- **Who checks:** Automated
- **Edge cases:** `rest.Filter("nope")` → a startup error naming `nope`.

## AC9: pagination

- **Check:** 45 products, queried with each pagination class.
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

- **Check:** A fixed dataset of products, then queries. Unit tests for `Q` on the ORM's test data.
- **Expect:**
  - **FieldFilter:**
    - `?in_stock=true` → only in-stock products
    - `?category=2` → only category 2
    - `?in_stock=maybe` → `400 {"in_stock": ["Must be a valid boolean."]}`
    - `?colour=red` → ignored
  - **SearchFilter:**
    - `?search=red shoe` → rows where both words appear, each in title or body
    - `?search="red shoe"` → the phrase
    - `?search=red,shoe` → the same as `red shoe`
    - `?search=50%` → only a literal `%`
  - **OrderingFilter:**
    - `?ordering=-price,title` → that order
    - `?ordering=secret` → ignored, so the viewset's ordering, then the model's `Meta()`
      ordering, then the primary key
    - with no `OrderingFields`, `?ordering=title` works, but a write-only field is ignored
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
  Then you follow the README's API quick start from scratch, in the shop folder from orm-core.
- **Expect:** The API serves the catalog, and the README steps work as written. The DRF →
  go-painless table covers serializers, viewsets, routers, hooks, actions, pagination, filters
  and errors. The differences from DRF are listed. AGENTS.md lists only commands that were run.
- **Who checks:** By you (the build and smoke test are also automated)
- **Edge cases:** None. This is a reading and trying check.
