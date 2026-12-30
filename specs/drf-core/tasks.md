# Tasks

Status: Building (spec revised for DRF's terms, DRF's declared-field order and django-filter's value handling, accepted again on 2026-12-30)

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
  - Files: rest/context.go, rest/request.go, rest/raise.go, rest/raise_test.go, rest/errors.go, rest/render.go, rest/viewset.go, rest/hooks.go, rest/serializer.go, rest/validate.go, rest/fields.go, rest/router.go, rest/resource.go, rest/serializer_test.go, rest/validate_test.go, rest/write_test.go, rest/hooks_test.go, rest/checks_test.go, rest/actions_test.go, rest/custom_test.go, rest/resource_test.go, rest/router_test.go, rest/errors_test.go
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

- [ ] AC1:
- [ ] AC2:
- [ ] AC3:
- [ ] AC4:
- [ ] AC5:
- [ ] AC6:
- [ ] AC7:
- [ ] AC8:
- [ ] AC9:
- [ ] AC10:
- [ ] AC11:
- [ ] AC12:
- [ ] AC13:
- [ ] AC14:

## Not checked by you

(Phases 1 and 2 were tried by you. Phase 3's first style was tried by you on 2026-12-30 and
rejected as reading like Go.)

- Phase 3 rework (T13, T14): a viewset written with `*rest.Request`, raised errors
  (`rest.Raise`, `Check`, `Must`), `Meta` as struct tags, `SerializerClass` and `_ rest.Action`
  tags, served over HTTP. You said continue on 2026-12-30 without trying it.
- Phase 4 (T15, T16, T17): `manage help` listing runserver and startapp, `runserver` with its
  startup lines, unapplied-migrations warning and port-in-use error, `startapp` and its
  refusals, `rest.Include` prefixes. You said continue on 2026-12-30 without trying it.
- Phase 5 (T18, T19): `painless.Date` fields through migrate and the API (`listed_on`,
  `sale_ends`), DRF's date format error, and declared `CategoryName`/`ParentName` fields in
  create and list. You said continue on 2026-12-30 without trying it.
- Phase 6 (T8, T9, T10): pagination envelopes and links, `?search=`, `?ordering=`,
  `?category=` and their errors over HTTP. You said continue on 2026-12-30 without trying it.

## Explained by you

Before finishing, you explain the code in your own words, so you can own it. Your answers go here.

## Decision records

None yet. One line per lasting decision, such as "- D1: docs/adr/0001-short-title.md".

## Owner notes

- Where to start reading:
- How to tell it is broken:
- How to turn it off or undo it:
