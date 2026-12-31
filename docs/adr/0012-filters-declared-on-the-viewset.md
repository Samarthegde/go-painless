# 12. Declare filtering, search, ordering and pagination on the viewset, as in DRF

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D9
- **Replaces:** Nothing

## Context

DRF configures filtering on the view: `filter_backends`, `filterset_fields`, `search_fields`,
`ordering_fields`, `ordering` and `pagination_class`, with `REST_FRAMEWORK` defaults. Two
viewsets of one model can filter differently. An earlier round of planning had put these lists
in the model's `painless.Meta`; the user's own DRF code showed the viewset was where they
belonged.

## Decision

`filterset_fields`, `search_fields`, `ordering_fields` and `ordering` are tags on the embedded
`ModelViewSet`. `FilterBackends` is a field holding a struct of embedded backends, in the order
they run, standing in for DRF's list. `PaginationClass` is a field whose tag sets the class's
attributes (`page_size:"50"`). `Settings.DefaultFilterBackends` and `DefaultPaginationClass`
apply when a viewset has none. The backends and paginators are interfaces, so users can write
their own. Startup checks the names.

## Consequences

- **We gain:** Viewsets configured where a DRF developer looks, with per-viewset choices.
- **We give up:** Filter options repeat on each viewset of a model. A struct of embedded
  backends is unusual Go.
- **Revisit when:** Users want one model's filters shared by many viewsets; a shared base
  viewset can carry the tags meanwhile.

## Alternatives

- **Lists in the model's `Meta`:** chosen first, then dropped as above.
- **Tags on model fields** (`painless:"...,search"`): mixes API options with column options.
- **`rest.Filter`, `rest.Search`, `rest.Sort` options:** a second way to say the same thing.
