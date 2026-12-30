# 15. Store dates as painless.Date in Postgres date columns

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D12
- **Replaces:** Nothing

## Context

Users' models have dates without times (`purchase_date`, `date`), like Django's `DateField`.
`time.Time` carries a time and a zone that a date doesn't have, and its value can shift with
the zone it's read in.

## Decision

`painless.Date` (year, month, day) is a field type stored in a Postgres `date` column, with
Django's `DateField` options: `default=2026-01-01`, `auto_now` and `auto_now_add` (in UTC),
`*painless.Date` for NULL, the comparison lookups, `ParseDate`, `DateOf` and `String`.
Migrations write `migrate.Date`. It implements `database/sql`'s `Scanner` and
`driver.Valuer`, so pgx reads and writes it, `Raw` included. `Save` refuses a zero or invalid
date. `rest` serializes it as DRF's `DateField`: `YYYY-MM-DD`. It is defined in `schema`, as
`Model` and `Meta` are, because `schema` must recognise it without importing `painless`.

## Consequences

- **We gain:** Dates that are just dates, the same in every zone, with Django's options.
- **We give up:** Another field type to keep in step across the schema, migrations, lookups,
  scanning and serializers.
- **Revisit when:** Users need `TimeField` or `DurationField`; they follow the same pattern.

## Alternatives

- **`time.Time` with a `date` tag option:** a date that carries a time and zone it doesn't
  have, and changes with the zone it's read in.
