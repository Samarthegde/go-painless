# Tasks

Status: Building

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

### Phase 3: Viewsets and serializers customise like DRF's class-based views

- [x] T6: Class-style wiring: `Register` takes a pointer, finds hook methods, wires the embedded type back so defaults call overrides and `v.ModelViewSet.X` is `super()`; serializer `Validate` and `Validate<Field>`; startup checks for wrong signatures, likely misspellings and unknown `Meta` names, all reported at once by `Handler()` (AC2, AC3, AC6)
  - Files: rest/hooks.go, rest/viewset.go, rest/serializer.go, rest/router.go, rest/hooks_test.go, rest/checks_test.go, rest/validate.go
- [x] T7: `GetObject`, detail and list actions with `rest.Response`, hand-written `rest.Serializer[T]`, and inline options (`rest.Resource[T]`, `rest.Allow`, `rest.Filter`, `rest.Search`, `rest.Sort`, options on `Register` overriding `Meta()`) (AC6, AC7, AC8)
  - Files: rest/viewset.go, rest/router.go, rest/resource.go, rest/serializer.go, rest/hooks.go, rest/errors.go, rest/actions_test.go, rest/custom_test.go, rest/resource_test.go, rest/router_test.go

### Phase 4: Lists paginate, filter, search and sort

- [ ] T8: Minimal `Q` objects in the ORM: `Q`, `And`, `Or`, `Not`, `QuerySet.Where`, built on the existing lookups with values as parameters (AC10)
  - Files: q.go, q_test.go, queryset.go, sqlbuild.go, lookups.go
- [ ] T9: `PageNumberPagination` and `LimitOffsetPagination` with DRF's envelope, links and parameter handling (AC9)
  - Files: rest/pagination.go, rest/viewset.go, rest/router.go, rest/pagination_test.go
- [ ] T10: `FieldFilter`, `SearchFilter` (DRF's term splitting, AND of ORs through `Q`) and `OrderingFilter`, with their startup checks (AC10)
  - Files: rest/filters.go, rest/viewset.go, rest/hooks.go, rest/filters_test.go

### Phase 5: The example shop serves an API, and the docs explain it

- [ ] T11: The example shop's API (`examples/shop/api`, `examples/shop/cmd/api`) with a smoke test, and the README's API quick start, DRF → go-painless table and differences from DRF (AC11)
  - Files: examples/shop/api/api.go, examples/shop/cmd/api/main.go, examples/shop/api_test.go, README.md
- [ ] T12: AGENTS.md lists the `rest` package and the new commands that were actually run (AC11)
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

## Not checked by you

None yet. One line per check you skipped, such as by saying continue without trying it.

## Explained by you

Before finishing, you explain the code in your own words, so you can own it. Your answers go here.

## Decision records

None yet. One line per lasting decision, such as "- D1: docs/adr/0001-short-title.md".

## Owner notes

- Where to start reading:
- How to tell it is broken:
- How to turn it off or undo it:
