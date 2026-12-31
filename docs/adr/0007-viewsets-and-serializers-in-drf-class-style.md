# 7. Write viewsets and serializers as DRF classes: embedded types, tags and fields

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D3
- **Replaces:** Nothing

## Context

DRF developers customise behaviour by subclassing: `class Meta` options, class attributes such
as `serializer_class`, overridden methods that call `super()`, and `@action` decorators. Go
has no classes, no inheritance and no method decorators. A first version used `Meta()` methods
returning option structs; the user tried it and found it read like Go rather than DRF.

## Decision

- Embed `rest.ModelViewSet[T]` or `rest.ModelSerializer[T]` in your own struct.
- `class Meta` options are a struct tag on the embedded type, with DRF's names:
  `fields`, `exclude`, `read_only_fields`, `write_only_fields` on serializers;
  `lookup_field`, `http_method_names` and the filter options on viewsets.
- Class attributes that hold classes are fields: `SerializerClass`, `PaginationClass`,
  `FilterBackends`.
- Hooks are overridden by method name (`GetQueryset`, `PerformCreate`, `ValidateTitle`, ...).
  `v.ModelViewSet.GetQueryset(r)` is `super()`.
- An `@action` is a blank field, ``_ rest.Action `action:"Publish" detail:"true"` ``.
- `Register` takes a pointer to the outer struct and wires the embedded type back to it, so
  defaults call the overrides. At startup it rejects wrong signatures, likely misspellings of
  hook names and unknown tag keys, all at once.
- `rest.Resource[T](rest.Allow(...))` serves a model without a class.

A DRF developer reads it as the class they would have written, and tags are already how
go-painless configures models (ADR 0002).

## Consequences

- **We gain:** Code shaped like DRF's, with mistakes reported at startup rather than at request
  time.
- **We give up:** Tags are strings, so typos are caught at startup, not by the compiler. An
  action's declaration sits in the struct, away from its method. The wiring uses reflection, so
  a misspelling far from any hook name isn't caught. One viewset value serves every request, so
  it can't hold per-request state.
- **Revisit when:** Users build deep hierarchies of shared viewsets (the checks see one level of
  hooks), or tag strings grow long enough to be hard to read.

## Alternatives

- **`Meta()` methods returning structs:** built first, and it read like Go, not DRF.
- **Function fields on a config struct:** no `super()`.
- **Comment directives (`//rest:action`) with a code generator:** a generate step before every
  build.
