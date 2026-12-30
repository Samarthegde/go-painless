# 8. Drive ModelSerializer from the ORM's field information, with an interface as the exit

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D4
- **Replaces:** Nothing

## Context

Most endpoints serialize a model's fields as they are, as DRF's `ModelSerializer` does. Some
need JSON that differs from the table: renamed keys, computed values, other shapes.

## Decision

`rest.ModelSerializer[T]` builds its fields from the ORM's field information and its tag,
following DRF's rules: which fields are required or read-only, how each type converts input,
foreign keys as ids and many-to-many fields as id lists. Read-only declared fields such as
`CategoryName rest.CharField` add keys (ADR 0014). A hand-written type implementing
`rest.Serializer[T]` (`ToRepresentation` and `ToInternal`) replaces it where the JSON must
differ.

## Consequences

- **We gain:** Short serializers by default, with an exit for unusual shapes.
- **We give up:** Reflection on every request, and two paths (model and hand-written) to keep
  consistent in viewsets.
- **Revisit when:** Users need nested or writable computed fields often enough that the
  interface becomes the norm.

## Alternatives

- **Typed serializer structs only:** verbose, and unlike DRF.
- **Reflection only:** no way out when the JSON must differ.
