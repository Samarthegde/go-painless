# 14. Declare serializer fields as typed struct fields, read-only for now

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D11
- **Replaces:** Nothing

## Context

DRF serializers often flatten related rows:
`category_name = CharField(source="category.name", read_only=True)`. A DRF class body has one
field per line, typed by its field class.

## Decision

Declared fields are fields of the serializer struct, typed by DRF's field class, with its
arguments as tags:
``CategoryName rest.CharField `source:"category.name" read_only:"true"` ``. The classes are
`CharField` (Python's `str()`), `IntegerField`, `FloatField`, `BooleanField`,
`DateTimeField`, `DateField` and `PrimaryKeyRelatedField`. `source` may follow foreign keys,
and a NULL key on the way gives `null`. The JSON key is the Go name in snake_case, or a
`name:"..."` tag. With `fields:"__all__"` they come right after `id`, as DRF orders them, and
an explicit `fields` list must name them. Lists load what the sources need with
`SelectRelated`, in the same query. In this version they are read-only.

## Consequences

- **We gain:** Flattened fields written as in DRF, checked at startup (unknown sources, sources
  through non-foreign keys, a class that doesn't fit the field), with no query per row.
- **We give up:** Writable declared fields and writable nested sources. A key that snake_case
  can't produce needs a `name` tag.
- **Revisit when:** Users need `SerializerMethodField` or writable flattened fields; a
  hand-written `rest.Serializer[T]` covers them until then.

## Alternatives

- **A `fields` map of names to definitions:** strings again, with no field types.
- **Nested serializers (`depth`):** they change the JSON shape rather than flatten it.
