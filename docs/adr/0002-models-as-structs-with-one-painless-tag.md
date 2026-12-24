# 2. Declare models as Go structs with one `painless` tag and a `Meta()` method

- **Status:** Accepted
- **Date:** 2026-12-24
- **Spec:** [specs/orm-core/requirements.md](../../specs/orm-core/requirements.md), decision D2
- **Replaces:** Nothing

## Context

Users write their models once and every query, migration and (later) API endpoint depends on
them. For a Django developer, a models file should read like `models.py`. Go has no
metaclasses or keyword arguments, so field options must live somewhere else: in struct tags,
in typed helper values, or in generated code.

## Decision

A model is a Go struct that embeds `painless.Model`, which gives it `ID int64` (`id bigserial`).
Each field has one `painless` struct tag using Django's option names: `max_length`, `text`,
`unique`, `db_index`, `default`, `auto_now_add`, `auto_now`, `db_column`, `blank`,
`verbose_name`, `null` (only on foreign keys), `on_delete` and `db_table`.

- **Nullable fields:** a pointer type (`*string`) makes a field nullable.
- **Relations:** use `painless.ForeignKey[T]` and `painless.ManyToMany[T]`.
- **Model options:** an optional `Meta()` method gives the table, ordering, indexes and
  unique_together.
- **Apps:** models are grouped explicitly with `painless.App("catalog", ...)`.
- **Mistakes:** startup checks, like Django's system checks, report every mistake at once as
  `app.Model.field: message`.

It reads like `models.py` and needs no code generation.

## Consequences

- **We gain:** Models a Django developer can read and write immediately, Django's table and
  column names derived from them, and one place for every field option.
- **We give up:**
  - Tag typos are caught at startup, not at compile time.
  - Relation fields are wrapper types (`.ID`, `.Get()`), not plain structs.
  - Go can't tell an unset field from one set to its zero value, so tag defaults are filled
    in by `painless.New[T]()`, not by struct literals.
- **Revisit when:** Users need compile-time checking of field options. That would mean
  generating typed code from the models.

## Alternatives

- **Standard Go tags** (`json`, `gorm`, `validate`): several tag systems per field, and none
  of them uses Django's names.
- **Typed field helpers via code generation:** compile-time safety, but a build step and models
  that no longer read like `models.py`.
