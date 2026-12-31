# Tasks

Status: Done (spec revised for DRF's terms, DRF's declared-field order, django-filter's value handling, the review's spec corrections, and DRF's error shapes outside serializers, accepted again on 2026-12-30)

## Tasks

### Phase 1: A read-only API answers list and retrieve over HTTP

- [x] T1: Foundations: an exported accessor for a model's field information in package `painless`; the `rest` package with `Context`, DRF-shaped errors (`ValidationError`, `FieldError`, `APIError`, `NotFound`, `Response`) and JSON rendering (UTF-8, HTML characters unescaped); the rest test harness (pgtest, test models migrated by the real migrations, a pgx query counter) (AC1, AC5)
  - Files: info.go, info_test.go, rest/doc.go, rest/context.go, rest/errors.go, rest/render.go, rest/errors_test.go, rest/main_test.go, rest/testmodels_test.go, rest/helpers_test.go
- [x] T2: `ModelSerializer` output: field names as keys, foreign keys as ids, many-to-many as id lists loaded with one query per field, datetimes as Python prints them, `SerializerMeta` with `Fields`, `Exclude`, `ReadOnlyFields`, `WriteOnlyFields` (AC1)
  - Files: rest/serializer.go, rest/fields.go, rest/serializer_test.go
- [x] T3: `ModelViewSet` list and retrieve, `ReadOnlyModelViewSet`, the router (`NewRouter`, `Settings`, `Register`, `Handler`), API root, trailing-slash redirect and `NoTrailingSlash`, `LookupField`, and the 404/405 errors; `QuerySet.Ordered` (Django's `ordered`) so lists add the primary-key order only when unordered (AC4, AC5)
  - Files: rest/viewset.go, rest/router.go, rest/router_test.go, queryset.go, queryset_test.go

### Phase 2: Writes validate like DRF and run in a transaction

- [x] T4: Input: request body parsing (empty body, non-object body, malformed JSON, 415), DRF's input conversion per type, required/blank/null/max_length rules from the `painless` tags, related ids and many-to-many lists, every field error reported together (AC2, AC5)
  - Files: rest/fields.go, rest/validate.go, rest/render.go, rest/serializer.go, rest/validate_test.go, rest/errors_test.go
- [x] T5: create, update, partial_update and destroy, each in one `painless.Atomic`; unique and unique_together checks before saving plus `IntegrityError` races mapped to the same 400; 409 for protected rows; 500 for panics and plain errors (AC2, AC4, AC5)
  - Files: rest/viewset.go, rest/validate.go, rest/errors.go, rest/router.go, rest/write_test.go, rest/errors_test.go, rest/context.go, rest/router_test.go, rest/validate_test.go

### Phase 3: Viewsets and serializers read like DRF

T6 and T7 built the first style (`Meta()` methods, `*rest.Context`, returned errors). The user
tried it on 2026-12-30 and chose DRF's terms instead (D3, D8); T13 and T14 rework it, keeping
every case their tests covered.

- [x] T6: Class-style wiring: `Register` takes a pointer, finds hook methods, wires the embedded type back so defaults call overrides and `v.ModelViewSet.X` is `super()`; serializer `Validate` and `Validate<Field>`; startup checks for wrong signatures, likely misspellings and unknown `Meta` names, all reported at once by `Handler()` (AC2, AC3, AC6)
  - Files: rest/hooks.go, rest/viewset.go, rest/serializer.go, rest/router.go, rest/hooks_test.go, rest/checks_test.go, rest/validate.go
- [x] T7: `GetObject`, detail and list actions with `rest.Response`, hand-written `rest.Serializer[T]`, and inline options (`rest.Resource[T]`, `rest.Allow`, `rest.Filter`, `rest.Search`, `rest.Sort`, options on `Register` overriding `Meta()`) (AC6, AC7, AC8)
  - Files: rest/viewset.go, rest/router.go, rest/resource.go, rest/serializer.go, rest/hooks.go, rest/errors.go, rest/actions_test.go, rest/custom_test.go, rest/resource_test.go, rest/router_test.go
- [x] T13: `*rest.Request` replaces `*rest.Context` (embeds `*http.Request`; `Data`, `QueryParams`, `DB`, `Action`, `Kwargs`, `Decode`), and errors are raised: `rest.Raise`, `Check`, `Must`, `Save`, `Delete`, recovered by the router; hooks lose their error results, `GetObject` raises its 404, `rest.QuerySet[T]` alias, `rest.Serializer[T]` with `ToRepresentation(r, obj) any` and `ToInternal(r, obj)`; every existing test moved to the new signatures (AC2, AC5, AC6, AC7)
  - Files: rest/context.go, rest/request.go, rest/raise.go, rest/raise_test.go, rest/errors.go, rest/render.go, rest/viewset.go, rest/hooks.go, rest/serializer.go, rest/validate.go, rest/fields.go, rest/router.go, rest/resource.go, rest/serializer_test.go, rest/validate_test.go, rest/write_test.go, rest/hooks_test.go, rest/checks_test.go, rest/actions_test.go, rest/custom_test.go, rest/resource_test.go, rest/router_test.go, rest/errors_test.go, rest/example_test.go, rest/example_serializer_test.go
- [x] T14: `class Meta` as struct tags (`fields`, `exclude`, `read_only_fields`, `write_only_fields`; `lookup_field`, `http_method_names`, and the filter tags `filterset_fields`, `search_fields`, `ordering_fields`, `ordering`, checked here and used in phase 6) with unknown-key checks; the `SerializerClass` field; actions declared with `_ rest.Action` tags; `rest.Resource[T](rest.Allow(...))` and `Allow` on `Register` only, removing `Filter`, `Search`, `Sort` and the `Meta()` methods (AC1, AC3, AC6, AC8)
  - Files: rest/tags.go, rest/tags_test.go, rest/serializer.go, rest/viewset.go, rest/resource.go, rest/hooks.go, rest/router.go, rest/serializer_test.go, rest/write_test.go, rest/hooks_test.go, rest/checks_test.go, rest/actions_test.go, rest/custom_test.go, rest/resource_test.go, rest/router_test.go, rest/validate_test.go, rest/raise_test.go

### Phase 4: A Django project layout with runserver and startapp

- [x] T15: `painless.Manage` accepts commands as well as apps (a `Command` type; `help` lists them), so packages built on the ORM can add their own (AC12)
  - Files: manage.go, manage_test.go
- [x] T16: `rest.URLPatterns`, `rest.Include` with one router and API root per prefix, and `URLPatterns.Handler(db, settings)` (AC12)
  - Files: rest/urls.go, rest/urls_test.go, rest/router.go
- [x] T17: `rest.Commands(urls, settings)`: `runserver [addr]` (Django's system-check and startup lines, the unapplied-migrations warning, port-in-use error) and `startapp <name>` (four starter files that compile, Django's refusals) (AC12)
  - Files: rest/commands.go, rest/commands_test.go

### Phase 5: Dates and declared fields

With `fields:"__all__"`, declared fields come right after `id`, as DRF orders them (corrected in
the spec and accepted on 2026-12-30).

- [x] T18: `painless.Date` in the ORM: the schema type (`date` column, `default=`, `auto_now`, `auto_now_add`, pointers), saving and scanning through pgx, the comparison lookups, `ParseDate` and `String`, and migrations (autodetector, writer, `sqlmigrate`) (AC14)
  - Files: date.go, date_test.go, schema/types.go, schema/model.go, schema/model_test.go, save.go, scan.go, lookups.go, lookups_test.go, testmodels_test.go, migrate/operations.go, migrate/writer.go, migrate/autodetector_test.go, migrate/writer_test.go, migrate/state.go, migrate/questioner.go, migrate/questioner_test.go, schema/checks_test.go
- [x] T19: DRF's `DateField` for `painless.Date` model fields (output, input, `Date has wrong format...`), and read-only declared fields (`rest.CharField`, `IntegerField`, `FloatField`, `BooleanField`, `DateTimeField`, `DateField`, `PrimaryKeyRelatedField`) with `source` through foreign keys, `name`, the `fields`-list check, and `SelectRelated` for lists (AC1, AC3, AC13)
  - Files: rest/fields.go, rest/declared.go, rest/declared_test.go, rest/serializer.go, rest/viewset.go, rest/validate.go, rest/testmodels_test.go, rest/serializer_test.go, rest/validate_test.go, rest/write_test.go

### Phase 6: Lists paginate, filter, search and sort, as the viewset declares

- [x] T8: Minimal `Q` objects in the ORM: `Q`, `And`, `Or`, `Not`, `QuerySet.Where`, built on the existing lookups with values as parameters (AC10)
  - Files: q.go, q_test.go, queryset.go, sqlbuild.go, lookups.go
- [x] T9: `PageNumberPagination` and `LimitOffsetPagination` with DRF's envelope, links and parameter handling; `Settings.DefaultPaginationClass` and the viewset's `PaginationClass` field with its tags (AC9)
  - Files: rest/pagination.go, rest/viewset.go, rest/router.go, rest/tags.go, rest/pagination_test.go
- [x] T10: `DjangoFilterBackend`, `SearchFilter` (DRF's term splitting, AND of ORs through `Q`) and `OrderingFilter`, reading the viewset's filter tags; `Settings.DefaultFilterBackends` and the viewset's `FilterBackends` field; the `ordering` tag ordering lists (AC10)
  - Files: rest/filters.go, rest/viewset.go, rest/tags.go, rest/filters_test.go, rest/router.go, rest/pagination.go, rest/tags_test.go, queryset.go, queryset_test.go

### Phase 7: The example shop serves an API, and the docs explain it

- [x] T11: The example shop in Django's layout (`catalog/serializers.go`, `views.go`, `urls.go`; the project's `urls.go` and `settings.go`; `rest.Commands` in its manage.go) with a smoke test, and the README's quick start (`startapp` to `runserver`), DRF → go-painless table and differences from DRF (AC11)
  - Files: examples/shop/catalog/models.go, examples/shop/catalog/serializers.go, examples/shop/catalog/views.go, examples/shop/catalog/urls.go, examples/shop/urls.go, examples/shop/settings.go, examples/shop/cmd/manage/main.go, examples/shop/api_test.go, README.md
- [x] T12: AGENTS.md lists the `rest` package and the new commands that were actually run (AC11)
  - Files: AGENTS.md

## Results

Run on 2026-12-30: `go test -race ./...` passes in every package (root, examples/shop,
internal/pgtest, migrate, rest, schema) and `go vet ./... && test -z "$(gofmt -l .)"` is clean.
Each tests.md expectation was mapped to the test that asserts it; the gaps found
(search_fields with an unknown name, an HTTP list with tags under the query counter,
`runserver 0.0.0.0:9000`, `help` without `startapp`, and `sqlmigrate`/`makemigrations` on date
fields) were given tests before this was recorded.

- [x] AC1: rest/serializer_test.go TestRepresentEveryType, TestRepresentMetaOptions,
  TestListOverHTTPWithoutQueryPerRow (20 products with tags = the queries of 2);
  rest/write_test.go TestEveryTypeRoundTrip (POST then GET, dates, NULL pointers, `[]` tags);
  rest/validate_test.go TestEveryTypeInput, TestDateInput (`2026-1-2`, DRF's date message).
- [x] AC2: rest/validate_test.go TestValidationMessages (every message in tests.md, full
  bodies); rest/write_test.go TestUniqueChecks, TestConcurrentCreatesOfOneTitle (one 201, one
  400); rest/hooks_test.go TestSerializerValidateHooks.
- [x] AC3: rest/checks_test.go, router_test.go TestHandlerReportsEveryProblem,
  resource_test.go TestOptionProblems, tags_test.go, declared_test.go TestDeclaredFieldProblems,
  actions_test.go TestActionProblems, filters_test.go TestFilterBackendProblems,
  pagination_test.go TestPaginationClassProblems: one error listing every problem.
- [x] AC4: rest/router_test.go TestListAndRetrieve, TestMethodNotAllowed, TestTrailingSlash,
  TestHead; rest/write_test.go TestCreateRetrieveUpdateDestroy, TestPutToMissingObject.
- [x] AC5: rest/write_test.go TestRequestBodyErrors (400, 415), TestProtectedDelete (409),
  TestFailingHookLeavesNothingSaved (generic 500); rest/router_test.go 404 cases.
- [x] AC6: rest/hooks_test.go, actions_test.go, raise_test.go: overrides, super calls,
  detail and list actions, raised errors, the request's transaction. Validation raised outside
  a serializer and without a message: hooks_test.go TestValidationErrorOutsideTheSerializer and
  TestValidationErrorWithoutMessage, actions_test.go TestActionErrors (`["Bad helper."]`),
  custom_test.go TestHandWrittenSerializer (`ToInternal` under `non_field_errors`).
- [x] AC7: rest/custom_test.go TestHandWrittenSerializer.
- [x] AC8: rest/resource_test.go: `Resource[T](Allow(...))` and `Allow` on `Register`.
- [x] AC9: rest/pagination_test.go TestPageNumberPagination, TestLimitOffsetPagination,
  TestNoPaginationAndEmptyPages (45 products; envelope, links, lenient parameters).
- [x] AC10: rest/filters_test.go (all three backends, the ordering tag, backend choice,
  filters with pagination, injection as text); q_test.go TestWhereWithQObjects, TestQErrors,
  TestQValuesAreParameters.
- [x] AC11: checked by you on 2026-12-30 (`checked AC11`), after following the README's API
  quick start. The automated part passes: examples/shop/api_test.go TestShopAPI (runserver of
  the shop's manage.go: create, pagination, search, ordering, validation errors, the action)
  and shop_test.go TestShop; Claude also followed the quick start from scratch, with the
  outputs shown.
- [x] AC12: manage_test.go TestManageHelpListsAddedCommands, TestManageRunsAddedCommand;
  rest/commands_test.go (runserver lines, unapplied-migrations warning, SystemCheckError, no
  DATABASE_URL, port in use, 0.0.0.0:9000; startapp files compiled in a temporary module and
  its refusals); rest/urls_test.go TestIncludeServesEachAppUnderItsPrefix.
- [x] AC13: rest/declared_test.go (sources through two foreign keys, null parent, Python str(),
  ignored in input, 20 vs 2 queries, explicit fields and name tags).
- [x] AC14: date_test.go TestDateFieldsSaveAndReadBack, TestDateLookups, TestParseDateAndString,
  TestDateDefaultIsCheckedAtStartup; manage_test.go TestManageCommandsOnDateFields (sqlmigrate
  shows date columns; makemigrations alters time.Time to Date); migrate autodetector and
  writer tests (migrate.Date in files that compile and replay).

## Not checked by you

(Phases 1 and 2 were tried by you. Phase 3's first style was tried by you on 2026-12-30 and
rejected as reading like Go.)

- Phase 3 rework (T13, T14): a viewset written with `*rest.Request`, raised errors
  (`rest.Raise`, `Check`, `Must`), `Meta` as struct tags, `SerializerClass` and `_ rest.Action`
  tags, served over HTTP. You said continue on 2026-12-30 without trying it.
- Phase 4 (T15, T16, T17): `manage help` listing runserver and startapp, `runserver` with its
  startup lines, unapplied-migrations warning and port-in-use error, `startapp` and its
  refusals, `rest.Include` prefixes. You said continue on 2026-12-30 without trying it.
- Phase 5 (T18, T19): `painless.Date` fields through migrate and the API, DRF's date format
  error, and declared `CategoryName`/`ParentName` fields in create and list, as in the scratch
  project's `ListedOn`/`SaleEnds` product (the example shop has no date field; the tests in
  date_test.go, rest/declared_test.go and rest/validate_test.go cover them). You said continue on 2026-12-30 without trying it.
- Phase 6 (T8, T9, T10): pagination envelopes and links, `?search=`, `?ordering=`,
  `?category=` and their errors over HTTP. You said continue on 2026-12-30 without trying it.
- Phase 7 (T11, T12): the example shop's own API under
  `go run ./examples/shop/cmd/manage runserver`. You checked AC11, the README's API quick start,
  but didn't say you ran the example shop itself; TestShopAPI covers it.

## Explained by you

1. **`POST /api/products/` from the router to the response** (accepted 2026-12-30):
   - Routing: `handler.ServeHTTP` redirects a clean path missing its trailing slash (301, when
     `NoTrailingSlash` is off and the path has a route), then `http.ServeMux` matches
     `/api/products/{$}` and calls `serveList`.
   - Dispatch: `dispatch` checks that POST is allowed for create (else 405 with `Allow`), builds a
     `*Request` with `newRequest`, and calls `handler.run`, which recovers raised errors and
     defaults the status to 201.
   - The body is read and parsed earlier, in `newRequest`, by `readData`: the 2.5 MiB limit
     (413), `Content-Type` `application/json` (415), UTF-8, and one JSON value decoded with
     `UseNumber` (400 for malformed JSON or trailing data). `newRequest` stores the data and the
     error as `r.Data` and `r.dataErr` without raising. `r.data()` calls `Check(r.dataErr)` and
     returns `r.Data`, so the error is raised only where the data is needed (create,
     update/partial_update after `GetObject`, extra actions, `Decode`); list and retrieve ignore
     a bad body.
   - `resource.create` resolves the serializer with `serializerFor` (from `GetSerializer`,
     checked for its configuration and model), takes the body with `r.data()`, and checks it is
     an object with `asObject`.
   - Inside `painless.Atomic`, with `r.DB` set to the transaction: `painless.New[T]()` fills
     defaults; `s.write` validates the fields, runs the `Validate<Field>` hooks, sets the fields,
     keeps many-to-many ids on `r.manyToMany`, checks `unique_together` and runs `Validate`;
     `PerformCreate` (by default `saveWithLinks`: `Save`, then `Set` on each many-to-many);
     `s.represent` renders the object. Returning nil commits.
   - Response: `handler.run` writes the headers, the 201 status, and the data as JSON with
     `writeJSON`.
2. **When a hook raises or the database fails inside `PerformCreate`** (accepted 2026-12-30):
   - Nothing is saved: `resource.create` runs `s.write`, `PerformCreate` and `s.represent` inside
     `painless.Atomic`, so an error raised (`Raise`, `Check`, `Must`) or returned unwinds out of
     the callback and `Atomic` rolls back the row and any many-to-many links.
   - `handler.run` recovers the raised error and answers `ep.answer(err)`
     (`clientError(res.uniqueError(err))`):
     - A `ValidationError` is a 400. Raised in `PerformCreate`, `rest.ValidationError("Closed.")`
       is `["Closed."]`: nothing wraps it, so `ValidationErrors.body()` sends the plain list. Raised
       in the serializer's `Validate`, it is `{"non_field_errors": ["Closed."]}`:
       `serializerPlan.runValidate` catches it and re-raises `asSerializerError(err)`, which moves
       the messages under `non_field_errors`. A `FieldError` is `{field: [...]}`.
     - An `APIError` gets its status and `{"detail": ...}`; a refused protected delete
       (`painless.ErrProtected`) becomes 409.
     - A unique violation (23505) on the model's table becomes the 400 of the checks before
       saving: under the field for a unique field, under `non_field_errors` for
       `unique_together`.
     - Any other error, or an unexpected panic, is a 500 `{"detail": "A server error
       occurred."}`, with the error and stack logged and never sent.
3. **Where to look when it breaks** (accepted 2026-12-30):
   - `runserver` refusing with `SystemCheckError`: `runserver` and `systemCheckError` in
     rest/commands.go, which call `urls.build(db, settings)`. That collects every configuration
     problem from `Router.Register` and `ModelViewSet.bind` (rest/router.go, rest/viewset.go):
     bad prefixes, missing or duplicate viewsets, invalid tags, wrong hook signatures, a
     misconfigured `SerializerClass`, `PaginationClass`, `FilterBackends`, `lookup_field` or
     `Action` field, and routes `ServeMux` refuses.
   - A list sending one query per row: `resource.list` in rest/viewset.go, which calls
     `qs.SelectRelated(s.selectRelated()...).PrefetchRelated(s.prefetch()...)` before `All`. For
     a `ModelSerializer`, check `serializerPlan.selectRelated()` and `manyToManyOutput()`
     (rest/serializer.go) and `declaredSpec.selectRelated()` (rest/declared.go) for a missing
     path or many-to-many field. A hand-written `Serializer[T]` returns nil for both
     (`customWriter` in rest/viewset.go), so relations it reads in `ToRepresentation`, or extra
     queries in hooks, run once per row unless `GetQueryset` loads them.

## Decision records

- D1: docs/adr/0005-api-layer-on-net-http-and-the-orm.md
- D2: docs/adr/0006-rest-layer-in-its-own-package.md
- D3: docs/adr/0007-viewsets-and-serializers-in-drf-class-style.md
- D4: docs/adr/0008-model-serializers-from-orm-field-information.md
- D5: docs/adr/0009-responses-match-drf-exactly.md
- D6: docs/adr/0010-minimal-q-objects-in-the-orm.md
- D7: none (not lasting: additions are backwards compatible)
- D8: docs/adr/0011-hooks-raise-errors.md
- D9: docs/adr/0012-filters-declared-on-the-viewset.md
- D10: docs/adr/0013-django-project-layout-with-runserver.md
- D11: docs/adr/0014-declared-serializer-fields-as-struct-fields.md
- D12: docs/adr/0015-painless-date-for-date-columns.md

## Owner notes

- Where to start reading: the README's "API quick start" and "Django REST framework →
  go-painless", then examples/shop (catalog/serializers.go, views.go, urls.go and the project's
  urls.go and settings.go). In the code: rest/router.go (`Register`, `build`, `dispatch`, `run`)
  for a request's path, rest/viewset.go for the actions and hooks, rest/serializer.go and
  rest/validate.go for serializers, rest/errors.go and rest/raise.go for how errors become
  responses. docs/adr/0005–0015 give the reasons.
- How to tell it is broken: `go test -race ./...` (database tests use Docker or
  `PAINLESS_TEST_POSTGRES`); `runserver` or `URLs.Handler` refusing to start with a
  `SystemCheckError` lists configuration mistakes; a 500 `{"detail": "A server error
  occurred."}` has its error and stack in the server log (`Settings.Logger`); a list getting
  slower with more rows usually means a relation isn't loaded with SelectRelated or
  PrefetchRelated (the query-counter tests in rest/serializer_test.go and declared_test.go show
  the pattern).
- How to turn it off or undo it: the API is opt-in. A project without `rest.Commands` in its
  manage.go and without `URLs.Handler` mounted serves nothing; removing them and the
  serializers.go, views.go and urls.go files leaves the ORM as before. The ORM additions
  (`painless.Date`, `Q`, `QuerySet.OrderedBy`, `Manage` commands) are backwards compatible;
  undoing a `painless.Date` field means a migration back to another type. To undo the whole
  feature, revert the drf-core commits on this branch.
