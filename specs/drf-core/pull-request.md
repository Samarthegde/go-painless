# drf-core: a Django REST framework–style API layer for go-painless

go-painless is for Django developers moving to Go. orm-core gave them Django's models,
migrations and QuerySets. What they write next is an API, and Go has no Django REST framework
(DRF): teams hand-write the same handlers, validation, error formats, pagination and filtering
for every model, and frontends written against a DRF backend can't be pointed at a Go backend
without changes.

**Kind:** MVP · **Delivery:** In phases

## What changed

- `AGENTS.md`
- `README.md`
- `date.go`
- `date_test.go`
- `docs/adr/0005-api-layer-on-net-http-and-the-orm.md`
- `docs/adr/0006-rest-layer-in-its-own-package.md`
- `docs/adr/0007-viewsets-and-serializers-in-drf-class-style.md`
- `docs/adr/0008-model-serializers-from-orm-field-information.md`
- `docs/adr/0009-responses-match-drf-exactly.md`
- `docs/adr/0010-minimal-q-objects-in-the-orm.md`
- `docs/adr/0011-hooks-raise-errors.md`
- `docs/adr/0012-filters-declared-on-the-viewset.md`
- `docs/adr/0013-django-project-layout-with-runserver.md`
- `docs/adr/0014-declared-serializer-fields-as-struct-fields.md`
- `docs/adr/0015-painless-date-for-date-columns.md`
- `examples/shop/api_test.go`
- `examples/shop/catalog/models.go`
- `examples/shop/catalog/serializers.go`
- `examples/shop/catalog/urls.go`
- `examples/shop/catalog/views.go`
- `examples/shop/cmd/manage/main.go`
- `examples/shop/settings.go`
- `examples/shop/urls.go`
- `info.go`
- `info_test.go`
- `lookups.go`
- `manage.go`
- `manage_test.go`
- `migrate/autodetector_test.go`
- `migrate/operations.go`
- `migrate/questioner.go`
- `migrate/questioner_test.go`
- `migrate/state.go`
- `migrate/writer.go`
- `migrate/writer_test.go`
- `q.go`
- `q_test.go`
- `queryset.go`
- `queryset_test.go`
- `rest/actions_test.go`
- `rest/checks_test.go`
- `rest/commands.go`
- `rest/commands_test.go`
- `rest/custom_test.go`
- `rest/declared.go`
- `rest/declared_test.go`
- `rest/doc.go`
- `rest/errors.go`
- `rest/errors_test.go`
- `rest/example_serializer_test.go`
- `rest/example_test.go`
- `rest/fields.go`
- `rest/filters.go`
- `rest/filters_test.go`
- `rest/helpers_test.go`
- `rest/hooks.go`
- `rest/hooks_test.go`
- `rest/main_test.go`
- `rest/pagination.go`
- `rest/pagination_test.go`
- `rest/raise.go`
- `rest/raise_test.go`
- `rest/render.go`
- `rest/request.go`
- `rest/resource.go`
- `rest/resource_test.go`
- `rest/router.go`
- `rest/router_test.go`
- `rest/serializer.go`
- `rest/serializer_test.go`
- `rest/tags.go`
- `rest/tags_test.go`
- `rest/testmodels_test.go`
- `rest/urls.go`
- `rest/urls_test.go`
- `rest/validate.go`
- `rest/validate_test.go`
- `rest/viewset.go`
- `rest/write_test.go`
- `save.go`
- `schema/checks_test.go`
- `schema/model.go`
- `schema/model_test.go`
- `schema/types.go`
- `sqlbuild.go`
- `testmodels_test.go`

## Decisions

- **D1: What does the API layer build on?** go-painless's own ORM and the standard library's `net/http` (Go 1.22+ routing patterns). The router is an `http.Handler`. This replaces the draft's gin + GORM. Gives up: gin's helpers inside hooks: they get `*http.Request` through `rest.Request`. Middleware must pass data to hooks through the request context. gin's `c.Set` values aren't visible unless the middleware also puts them there. A small optional gin helper can bridge that later. Path routing and the trailing-slash redirect are ours to write and test.
- **D2: Where does the REST layer live?** A subpackage, `rest`: `rest.ModelViewSet[T]`, `rest.ModelSerializer[T]`, `rest.NewRouter`, `rest.URLPatterns` and the rest; options are tags (D3), not `Meta` types. The planning note's spelling `painless.ModelViewSet[T]` becomes `rest.ModelViewSet[T]`. Gives up: Two imports in API code. The ORM must export a little of what was internal (field information).
- **D3: How are viewsets and serializers customised?** Class style in DRF's terms. This was revised on 2026-12-30: the user tried the first version, with `Meta()` methods, `*rest.Context` and returned errors, and found it read like Go rather than DRF. tag on the embedded type, with DRF's names. `serializer_class` is a `SerializerClass` field. likely misspellings and unknown tag keys at startup. Gives up: complete them.
- **D4: How do serializers work?** `ModelSerializer[T]` driven by the ORM's field information and its struct tag, plus a `rest.Serializer[T]` interface for hand-written typed serializers. Gives up: Reflection per request, and two code paths to keep consistent.
- **D5: How closely do responses match DRF?** Identical status codes, shapes, messages and input conversion to DRF 3.18, as read from its source (R2), except for the deliberate differences listed above. Gives up: DRF's awkward parts come along: error lists per field, lenient pagination and ordering, `"5"` accepted as an integer.
- **D6: How does search get OR, which the ORM lacks?** Minimal Django `Q` objects in the ORM: `And`, `Not` and `QuerySet.Where(q)`. Gives up: A public ORM API to keep stable. orm-core had deferred `Q` objects; this brings in the smallest part of them.
- **D7: Which filtering and pagination features?** DRF's built-ins with DRF's semantics: `DjangoFilterBackend` (exact, for `filterset_fields`), `SearchFilter`, `OrderingFilter`, `PageNumberPagination` and `LimitOffsetPagination`, none on unless configured. All are interfaces, so users can write their own. Gives up: Range and lookup filters. A forgotten pagination setting returns whole tables, as in DRF.
- **D8: How do hooks and actions report errors?** They raise, as DRF code does. `rest.Raise(err)` panics with a value the router recovers and answers (400, 404, 409, ...). `GetObject` raises its own 404. `rest.Check`, `rest.Must`, `rest.Save` and `rest.Delete` raise the errors of ORM calls. Hooks have no error results. A panic not raised this way is a 500, logged with its stack.
- **D9: Where are filtering, search and ordering declared?** On the viewset, as in DRF: `filterset_fields`, `search_fields`, `ordering_fields` and `ordering` are tags on the embedded `ModelViewSet`, and `filter_backends` and `pagination_class` are the `FilterBackends` and `PaginationClass` fields. `Settings.DefaultFilterBackends` and `DefaultPaginationClass` apply when a viewset has none. `Handler()` checks the names. Gives up: Filter options repeat on each viewset of a model. A struct of embedded backends stands in for DRF's list, which is unusual Go.
- **D10: How is a project laid out and served?** Like a Django project. is its `REST_FRAMEWORK`. and `startapp`. Gives up: manage.go imports `rest` in API projects. The files are a convention, not enforced. `startapp` writes empty starters; it isn't the code generator.
- **D11: How are declared serializer fields written?** As fields of the serializer struct, typed by DRF's field class (`rest.CharField`, `rest.DateField`, ...) with its arguments as tags (`source`, `read_only`). In this spec they are read-only, and `source` may follow foreign keys. Lists load what the sources need with `SelectRelated`. Gives up: Writable declared fields and writable nested sources wait for a later spec. The JSON key is the Go field's name in snake_case (`AssetNumber` → `asset_number`); a key snake_case can't produce, such as `assetNumber`, takes a `name:"assetNumber"` tag.
- **D12: How does the ORM store dates?** A `painless.Date` type (year, month, day) for Postgres `date` columns, with Django's `DateField` options (`default=`, `auto_now`, `auto_now_add`), NULL through a pointer, the comparison lookups, and migrations. `rest` reads and writes it as DRF's `DateField`. Gives up: Another field type to keep in step across the schema, migrations, lookups, scanning and the serializer. No time-zone conversion: a date is the same everywhere.

## How it was checked

| Criterion | Checked by | Result |
|---|---|---|
| AC1: `ModelSerializer` outputs and accepts every supported field type: foreign keys as ids, many-to-many as id lists, datetimes and dates as DRF prints them. It honours the `fields`, `exclude`, `read_only_fields` and `write_only_fields` tags, and lists load many-to-many ids without one query per row. | Automated | rest/serializer_test.go TestRepresentEveryType, TestRepresentMetaOptions, TestListOverHTTPWithoutQueryPerRow (20 products with tags = the queries of 2); rest/write_test.go TestEveryTypeRoundTrip (POST then GET, dates, NULL pointers, `[]` tags); rest/validate_test.go TestEveryTypeInput, TestDateInput (`2026-1-2`, DRF's date message). |
| AC2: Validation matches DRF's messages, shape and input conversion. That covers required, blank, null, max_length, wrong types, missing or mistyped related ids, empty many-to-many, unique, unique_together, `Validate<Field>` and `Validate`. Every error in one request is reported together. | Automated | rest/validate_test.go TestValidationMessages (every message in tests.md, full bodies); rest/write_test.go TestUniqueChecks, TestConcurrentCreatesOfOneTitle (one 201, one 400); rest/hooks_test.go TestSerializerValidateHooks. |
| AC3: `Handler()` and `runserver` return one error listing every configuration problem. That covers misspelled or wrongly typed hooks, unknown tag keys, unknown field names in tags or options, a non-string search field, a `SerializerClass`, `FilterBackends` member or `PaginationClass` of the wrong kind, declared fields with a bad `source` or missing from `fields`, actions naming a missing or wrongly typed method, duplicate action names, and a duplicate prefix. Each problem names the type and the field, tag or method. | Automated | rest/checks_test.go, router_test.go TestHandlerReportsEveryProblem, resource_test.go TestOptionProblems, tags_test.go, declared_test.go TestDeclaredFieldProblems, actions_test.go TestActionProblems, filters_test.go TestFilterBackendProblems, pagination_test.go TestPaginationClassProblems: one error listing every problem. |
| AC4: `ModelViewSet` serves list, create, retrieve, update, partial_update and destroy at DRF's URLs and status codes, with and without the trailing slash, and with a custom `lookup_field`. `ReadOnlyModelViewSet` answers writes with 405. The API root lists every prefix. | Automated | rest/router_test.go TestListAndRetrieve, TestMethodNotAllowed, TestTrailingSlash, TestHead; rest/write_test.go TestCreateRetrieveUpdateDestroy, TestPutToMissingObject. |
| AC5: Every row of the error table and every deliberate difference gives its documented status and body. | Automated | rest/write_test.go TestRequestBodyErrors (400, 415), TestProtectedDelete (409), TestFailingHookLeavesNothingSaved (generic 500); rest/router_test.go 404 cases. |
| AC6: Overridden `GetQueryset`, `GetSerializer`, `GetObject` and `Perform*` methods run, and `super()` through the embedded type works. Detail and list actions declared with `_ rest.Action` run. An error raised by a hook or action gives the matching response, and a failing write hook leaves nothing saved. | Automated | rest/hooks_test.go, actions_test.go, raise_test.go: overrides, super calls, detail and list actions, raised errors, the request's transaction. Validation raised outside a serializer and without a message: hooks_test.go TestValidationErrorOutsideTheSerializer and TestValidationErrorWithoutMessage, actions_test.go TestActionErrors (`["Bad helper."]`), custom_test.go TestHandWrittenSerializer (`ToInternal` under `non_field_errors`). |
| AC7: A hand-written `rest.Serializer[T]` works in a viewset in place of `ModelSerializer`. | Automated | rest/custom_test.go TestHandWrittenSerializer. |
| AC8: `rest.Resource[T](rest.Allow(...))` serves a resource without a class, and `rest.Allow` passed to `Register` overrides a viewset's `http_method_names`. | Automated | rest/resource_test.go: `Resource[T](Allow(...))` and `Allow` on `Register`. |
| AC9: Both pagination classes match DRF's envelope, links and handling of bad parameters. With no pagination, the list is a plain array. | Automated | rest/pagination_test.go TestPageNumberPagination, TestLimitOffsetPagination, TestNoPaginationAndEmptyPages (45 products; envelope, links, lenient parameters). |
| AC10: `DjangoFilterBackend`, `SearchFilter` and `OrderingFilter`, configured on the viewset, match DRF's semantics, alone and combined with pagination, and the `ordering` tag orders lists. The ORM's `Q`, `And`, `Or`, `Not` and `Where` return the right rows, with values as parameters. | Automated | rest/filters_test.go (all three backends, the ordering tag, backend choice, filters with pagination, injection as text); q_test.go TestWhereWithQObjects, TestQErrors, TestQValuesAreParameters. |
| AC11: The example shop serves its catalog as an API in Django's layout (`serializers.go`, `views.go`, `urls.go`) with `runserver`. The README (quick start, DRF → go-painless table, differences from DRF) works when followed from scratch. AGENTS.md lists the new commands. | You, confirmed | checked by you on 2026-12-30 (`checked AC11`), after following the README's API quick start. The automated part passes: examples/shop/api_test.go TestShopAPI (runserver of the shop's manage.go: create, pagination, search, ordering, validation errors, the action) and shop_test.go TestShop; Claude also followed the quick start from scratch, with the outputs shown. |
| AC12: `runserver` serves the project's `URLPatterns` after the startup checks, warns about unapplied migrations, and exits 1 listing the problems when the configuration is wrong. `startapp blog` writes four starter files that compile, and refuses an existing directory or an invalid name. `rest.Include` serves each app under its prefix, with one API root per prefix. | Automated | manage_test.go TestManageHelpListsAddedCommands, TestManageRunsAddedCommand; rest/commands_test.go (runserver lines, unapplied-migrations warning, SystemCheckError, no DATABASE_URL, port in use, 0.0.0.0:9000; startapp files compiled in a temporary module and its refusals); rest/urls_test.go TestIncludeServesEachAppUnderItsPrefix. |
| AC13: Read-only declared fields output the value their `source` reaches through foreign keys, `null` past a NULL foreign key, and are ignored in input. A list of them loads the related rows in the same query as the list. | Automated | rest/declared_test.go (sources through two foreign keys, null parent, Python str(), ignored in input, 20 vs 2 queries, explicit fields and name tags). |
| AC14: `painless.Date` fields migrate to `date` columns, save and read back unchanged (NULL through a pointer), take `default=`, `auto_now` and `auto_now_add`, filter with the comparison lookups, and serialize as DRF's `DateField`. | Automated | date_test.go TestDateFieldsSaveAndReadBack, TestDateLookups, TestParseDateAndString, TestDateDefaultIsCheckedAtStartup; manage_test.go TestManageCommandsOnDateFields (sqlmigrate shows date columns; makemigrations alters time.Time to Date); migrate autodetector and writer tests (migrate.Date in files that compile and replay). |

- Quality command: `go vet ./... && test -z "$(gofmt -l .)"` passed.
- Test command: `go test -race ./...` passed.

## Review

Verdict: Ready, on 2026-12-30 18:36. Full report: `specs/drf-core/review.md`.

## Not checked by a person

- Phase 3 rework (T13, T14): a viewset written with `*rest.Request`, raised errors (`rest.Raise`, `Check`, `Must`), `Meta` as struct tags, `SerializerClass` and `_ rest.Action` tags, served over HTTP. You said continue on 2026-12-30 without trying it.
- Phase 4 (T15, T16, T17): `manage help` listing runserver and startapp, `runserver` with its startup lines, unapplied-migrations warning and port-in-use error, `startapp` and its refusals, `rest.Include` prefixes. You said continue on 2026-12-30 without trying it.
- Phase 5 (T18, T19): `painless.Date` fields through migrate and the API, DRF's date format error, and declared `CategoryName`/`ParentName` fields in create and list, as in the scratch project's `ListedOn`/`SaleEnds` product (the example shop has no date field; the tests in date_test.go, rest/declared_test.go and rest/validate_test.go cover them). You said continue on 2026-12-30 without trying it.
- Phase 6 (T8, T9, T10): pagination envelopes and links, `?search=`, `?ordering=`, `?category=` and their errors over HTTP. You said continue on 2026-12-30 without trying it.
- Phase 7 (T11, T12): the example shop's own API under `go run ./examples/shop/cmd/manage runserver`. You checked AC11, the README's API quick start, but didn't say you ran the example shop itself; TestShopAPI covers it.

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

## Ownership

The developer explained the code in their own words (2 answers, in `specs/drf-core/tasks.md`).

- Where to start reading: the README's "API quick start" and "Django REST framework → go-painless", then examples/shop (catalog/serializers.go, views.go, urls.go and the project's urls.go and settings.go). In the code: rest/router.go (`Register`, `build`, `dispatch`, `run`) for a request's path, rest/viewset.go for the actions and hooks, rest/serializer.go and rest/validate.go for serializers, rest/errors.go and rest/raise.go for how errors become responses. docs/adr/0005–0015 give the reasons.
- How to tell it is broken: `go test -race ./...` (database tests use Docker or `PAINLESS_TEST_POSTGRES`); `runserver` or `URLs.Handler` refusing to start with a `SystemCheckError` lists configuration mistakes; a 500 `{"detail": "A server error occurred."}` has its error and stack in the server log (`Settings.Logger`); a list getting slower with more rows usually means a relation isn't loaded with SelectRelated or PrefetchRelated (the query-counter tests in rest/serializer_test.go and declared_test.go show the pattern).
- How to turn it off or undo it: the API is opt-in. A project without `rest.Commands` in its manage.go and without `URLs.Handler` mounted serves nothing; removing them and the serializers.go, views.go and urls.go files leaves the ORM as before. The ORM additions (`painless.Date`, `Q`, `QuerySet.OrderedBy`, `Manage` commands) are backwards compatible; undoing a `painless.Date` field means a migration back to another type. To undo the whole feature, revert the drf-core commits on this branch.

---
Planned and checked with Blueprint. Spec: `specs/drf-core/`
