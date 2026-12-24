# 4. Write queries with Django-style string lookups, checked when the query runs

- **Status:** Accepted
- **Date:** 2026-12-24
- **Spec:** [specs/orm-core/requirements.md](../../specs/orm-core/requirements.md), decision D4
- **Replaces:** Nothing

## Context

Every query in user code uses the query API, so its shape is hard to change later. Django
developers write `Product.objects.filter(price__gte=10).exclude(...).order_by("-price")`. Go
has no keyword arguments, so a field and lookup must be named either as a string or through
generated, typed helpers.

## Decision

QuerySets take Django's lookups as strings: `painless.Objects[Product](db).Filter("price__gte", 10)`.

- **Chaining:** it is immutable. Each call returns a new QuerySet, so reusing a base QuerySet
  is safe.
- **When SQL runs:** nothing hits the database until a terminal method (`All`, `First`,
  `Get`, `Count`, `Exists`, `Update`, `Delete`).
- **Checking names:** field names and lookups are checked against the model when the query is
  built. Mistakes come back from the terminal method with Django's messages, such as
  `Cannot resolve keyword 'pricee' into field. Choices are: ...`.
- **Values:** they always go as SQL parameters, and `%` and `_` in `contains`-style lookups
  match literally.

It is what Django developers type, and it needs no code generation.

## Consequences

- **We gain:** Queries that look like Django's, the same lookups (`exact`, `icontains`, `in`,
  `range`, `isnull`, ...), and Django's error messages.
- **We give up:** Typos in field names and lookups are runtime errors, not compile errors.
- **Revisit when:** Large codebases want compile-time safety. Typed helpers could be generated
  later on top of the same QuerySet.

## Alternatives

- **Typed field helpers** (`catalog.ProductFields.Price.Gte(10)`): compile-time checking, but
  it needs generated code and reads less like Django.
