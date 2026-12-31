# 10. Add minimal Django Q objects to the ORM

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D6
- **Replaces:** Nothing

## Context

DRF's `SearchFilter` keeps rows where every search term appears in at least one of the search
fields: an AND of ORs. The ORM only joined filters with AND. orm-core had left Django's `Q`
objects for later.

## Decision

The ORM gains the smallest useful part of `Q`: `painless.Q(lookup, value)`, `And`, `Or`,
`Not`, the methods `c.And(other)` and `c.Or(other)`, and `QuerySet.Where(c)`. They are built on
the existing lookups, so values stay SQL parameters and field names are checked as for
`Filter`. `Not` keeps rows where a column is NULL, as `Exclude` does, and the zero
`Condition`, like Django's empty `Q()`, matches every row.

## Consequences

- **We gain:** SearchFilter with DRF's semantics, and `Q` for users' own queries.
- **We give up:** More public ORM API to keep stable.
- **Revisit when:** Users need `F` expressions, `Q` inside `Exclude`, or lookups across
  relations.

## Alternatives

- **A search-only `qs.Search` method:** a one-off that `Q` would later duplicate.
- **One search field only:** breaks DRF parity for the common title-and-body setup.
