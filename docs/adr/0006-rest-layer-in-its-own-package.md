# 6. Put the REST layer in its own package, rest

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D2
- **Replaces:** Nothing

## Context

The REST layer's types need Django-like names: `ModelViewSet`, `ModelSerializer`, `Router`,
`Settings`. In the root package `painless`, names such as `Meta` already mean a model's
options, and the package is the ORM's public API. Django keeps `rest_framework` apart from
`django.db`.

## Decision

The layer is the subpackage `github.com/Samarthegde/go-painless/rest`: `rest.ModelViewSet[T]`,
`rest.ModelSerializer[T]`, `rest.NewRouter`, `rest.URLPatterns` and the rest. The ORM exports
what the layer needs to read: `painless.Info[T]()` returns a model's field information. It also
exports `painless.Command`, which lets `rest` add `runserver` and `startapp` to `Manage`.

## Consequences

- **We gain:** Names that read like DRF's, with no clash with the ORM's. The ORM package stays
  focused, and the split mirrors Django's.
- **We give up:** API code imports two packages. A little of the ORM's internals became public
  API (`Info`, `ModelInfo`, `Field`, `Command`).
- **Revisit when:** Never on its own. Merging the packages later would break every user's
  imports.

## Alternatives

- **The root package with renamed types** (`painless.ViewSetMeta`): one import, but a crowded
  package and names unlike DRF's.
