# How we will prove it works

Written before the code, so the tests check what was agreed and not what happened to be built.

Test command: `go test ./...`

Quality command: `go vet ./... && test -z "$(gofmt -l .)"`

Both are built into Go, so there's no new dependency. A stricter linter can come later.

**Approach.** Most tests are HTTP-level: build a gin engine with test models (Category, Tag,
Product, plus one model per edge case), call it with `httptest`, and compare status codes and
JSON bodies to **expected bodies written by hand from DRF 3.18's behaviour** (R2), not from our
own output. Tests hit a real Postgres: `PAINLESS_TEST_POSTGRES` if set, otherwise a throwaway
container started with the `docker` command and always removed afterwards. If neither is
available, they skip with a message. Each test starts from empty tables. Strings marked "from
memory" in R2 are checked against DRF and Django source in the first phase, before tests use them.

## AC1: ModelSerializer reads and writes every supported type

- **Check:** Round-trip tests: POST then GET a model with string, int, uint, float, bool,
  `time.Time`, a pointer of each, a foreign key and a many-to-many. Then the same with `Fields`,
  `Exclude`, `ReadOnlyFields` and `WriteOnlyFields` set.
- **Expect:** Output keys come from `json` tags, the foreign key appears as `"category": 3`, and
  many-to-many as `"tags": [1, 2]`. Datetimes are RFC 3339 in UTC. Excluded fields are absent.
  Read-only fields in input are ignored. Write-only fields are accepted but never output.
- **Who checks:** Automated
- **Edge cases:** Nullable pointer sent as `null` → stored as NULL and returned as `null`. Empty
  many-to-many `[]` → `"tags": []`, not `null`. Duplicate pks `[1, 1]` → stored once. `id` in a POST
  body is ignored.

## AC2: validation matches DRF

- **Check:** Table-driven tests: one request per case, comparing the full JSON body.
- **Expect:** these exact bodies, among others:
  - missing required → `{"title": ["This field is required."]}`
  - `""` on a required string → `["This field may not be blank."]`
  - `null` on a non-pointer → `["This field may not be null."]`
  - 201 characters with `max=200` → `["Ensure this field has no more than 200 characters."]`
  - `"price": "abc"` → `["A valid number is required."]`
  - `"category": 99` → `["Invalid pk \"99\" - object does not exist."]`
  - `"category": "x"` → `["Incorrect type. Expected pk value, received str."]`
  - `"tags": 5` → `["Expected a list of items but got type \"int\"."]`
  - a duplicate unique title → `["product with this title already exists."]`
  - `Validate` returning a non-field error → `{"non_field_errors": [...]}`
- **Who checks:** Automated
- **Edge cases:** Three invalid fields in one request → all three keys present. Required `bool`
  sent as `false` and required int as `0` → accepted (no gin zero-value trap). A `FieldValidator`
  error appears under its field. Unknown JSON keys → ignored, like DRF. Two concurrent creates with
  the same unique title → one `201`, one `400` with the unique message, never a `500`.

## AC3: Register fails early on mistakes

- **Check:** Unit tests calling `Register` with bad configurations.
- **Expect:** A panic or returned error at startup whose message names the model and field, for:
  an unsupported field type (e.g. `map[string]any`), an unknown name in `Fields`, `Exclude`,
  `ReadOnlyFields`, `FilterFields`, `SearchFields` or `OrderingFields`, a non-string field in
  `SearchFields`, and a prefix registered twice.
- **Who checks:** Automated
- **Edge cases:** An unsupported field that's excluded → no error. An unsupported field on a model
  used with a custom `Serializer` → no error.

## AC4: viewset routes and status codes

- **Check:** HTTP tests for every action on `ModelViewSet` and `ReadOnlyModelViewSet`, with the
  trailing slash on and off, and a custom `LookupField`.
- **Expect:** list `200` (array), create `201`, retrieve `200`, PUT `200`, PATCH `200` changing only
  the sent fields, DELETE `204` with an empty body. A write to a read-only viewset → `405` with
  DRF's message. `GET /api/` → `{"products": "http://example.com/api/products/", ...}`.
- **Who checks:** Automated
- **Edge cases:** PUT missing a required field → `400`. PATCH missing it → fine. PATCH `{}` →
  `200`, unchanged. PATCH `"tags": []` clears the links. Lookup by slug when `LookupField: "slug"`.

## AC5: error responses

- **Check:** HTTP tests for each row of the error table in requirements.md.
- **Expect:** Exact bodies and status codes from the table. A handler that panics →
  `500 {"detail": "A server error occurred."}` with no stack trace or SQL in the body. Deleting a
  protected category → `409` with a `detail`.
- **Who checks:** Automated
- **Edge cases:** `GET /api/products/abc/` → `404`. Empty body on POST → `400` (parse error).
  `Content-Type: application/json; charset=utf-8` → accepted.

## AC6: hooks and extra actions

- **Check:** HTTP tests with each hook set.
- **Expect:**
  - `GetQueryset` filtering to `in_stock` hides other rows from list *and* retrieve (`404`).
  - `GetSerializer` returns a different serializer for `list` → list uses it.
  - `PerformCreate` setting a field before `save()` → the field is stored.
  - `PerformDestroy` returning `painless.APIError{Status: 403}` → `403` and the row still exists.
  - A detail action at `POST /api/products/{id}/publish/` gets the object, and returns `404`
    for a missing id. A list action at `GET /api/products/featured/` works.
- **Who checks:** Automated
- **Edge cases:** `PerformCreate` failing after many-to-many links are set → no product row and
  no join rows (transaction rolled back). An action name that clashes with a lookup value doesn't
  shadow retrieve.

## AC7: custom typed Serializer

- **Check:** A test viewset uses a hand-written `Serializer[Product]` with its own input and
  output structs (e.g. output renames `title` to `name` and adds a computed `display_price`).
- **Expect:** Create and retrieve use the custom shapes, and validation errors from it come back in
  DRF format.
- **Who checks:** Automated
- **Edge cases:** A custom serializer returning a plain Go error (not a `ValidationError`) → `500`
  with the generic detail.

## AC8: pagination

- **Check:** Create 45 products, then query with each pagination class.
- **Expect:**
  - **PageNumber** (`PageSize: 20`): page 1 → `count: 45`, `next` = `http://example.com/api/products/?page=2`, `previous: null`, 20 results. Page 3 → 5 results, `next: null`. `page=4` or `page=abc` → `404 {"detail": "Invalid page."}`.
  - **LimitOffset** (default 20, `MaxLimit: 30`): `limit=10&offset=40` → 5 results. `limit=500` → 30 results. `limit=abc` → 20. `offset=-3` → treated as 0.
  - No pagination setting → a plain JSON array of all 45.
- **Who checks:** Automated
- **Edge cases:** An empty table → `count: 0, results: []`. `next`/`previous` keep other query
  parameters (filters, search, ordering).

## AC9: filtering, search, ordering

- **Check:** A fixed dataset of products, then queries.
- **Expect:**
  - `?in_stock=true` → only in-stock. `?category=2` → only category 2. `?in_stock=maybe` → `400 {"in_stock": ["Must be a valid boolean."]}`. `?colour=red` → ignored.
  - `?search=red shoe` → titles containing both words, in any field listed. `?search="red shoe"` → the phrase. `?search=50%` → matches a literal `%`.
  - `?ordering=-price,title` → that order. `?ordering=secret` → ignored, default ordering used. With no `Ordering` set → primary key order.
- **Who checks:** Automated
- **Edge cases:** All three combined with pagination → the `count` reflects the filtered set.
  `?search=` (empty) → no filtering. A SQL-looking search (`'; DROP TABLE`) → treated as plain text.

## AC10: example app and docs

- **Check:** `go build ./examples/...` and a smoke test running the shop example against the test
  Postgres (automated). Then follow the README from scratch in a new folder (by you).
- **Expect:** The example builds, starts, and serves CRUD for its models. The README quick start
  works as written. The DRF → go-painless mapping table covers every concept in the goals. The
  differences from DRF are listed. `AGENTS.md` lists only commands that were actually run.
  `CLAUDE.md` is `@AGENTS.md`.
- **Who checks:** By you (the build and smoke test are also automated)
- **Edge cases:** None. This is a reading and trying check.
