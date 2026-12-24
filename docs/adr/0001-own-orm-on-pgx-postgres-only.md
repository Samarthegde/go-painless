# 1. Build our own ORM on pgx, for Postgres only

- **Status:** Accepted
- **Date:** 2026-12-24
- **Spec:** [specs/orm-core/requirements.md](../../specs/orm-core/requirements.md), decision D1
- **Replaces:** Nothing

## Context

go-painless is for Django developers moving to Go. They expect Django-style models: one tag
with Django's option names, Django's table and column names (`catalog_product`,
`category_id`, `catalog_product_tags`), and Django's migration workflow. The planned
DRF-style API layer (spec drf-core) needs a model layer that works this way underneath it.

The first draft of go-painless used GORM. GORM's source shows it reads only `gorm` tags, needs
an explicit `CategoryID` field next to a belongs-to relation and a `many2many` tag for join
tables, and its naming hook sees only the struct name, not the app. Each of these works
against a Django-style model, so we would be fighting GORM at every step.

## Decision

go-painless has its own ORM (package `painless`) and migrations (package `painless/migrate`),
built directly on `github.com/jackc/pgx/v5`, the only third-party dependency. It supports
Postgres only.

Supporting one database lets us rely on Postgres's transactional DDL, which gives each
migration its own transaction, and on its advisory locks and error codes, without an
abstraction layer.

## Consequences

- **We gain:** A model layer that behaves like Django's, with names, messages and workflow a
  Django developer recognises, and full control over the SQL it sends.
- **We give up:** GORM's maturity, ecosystem and plugins. We own SQL generation, NULL handling,
  type scanning and SQL safety. Every value goes as a parameter, and identifiers come only from
  the validated schema, quoted. Users on MySQL or SQLite can't use go-painless.
- **Revisit when:** Users need features of mature ORMs that we don't have yet, such as
  aggregates, joins across relations in filters, or other databases, and `Raw` plus direct pgx
  access are no longer enough as escape hatches.

## Alternatives

- **GORM with go-painless tags on top:** two tag systems on every field, and the Django feel
  leaks wherever GORM's conventions show through.
- **GORM with standard GORM tags:** not Django-like, which defeats the purpose of the project.
- **database/sql with several drivers:** more work for every feature, and we would lose the
  Postgres features the migration executor relies on.
