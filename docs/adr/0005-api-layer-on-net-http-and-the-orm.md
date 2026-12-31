# 5. Build the API layer on net/http and go-painless's own ORM

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D1
- **Replaces:** Nothing

## Context

go-painless needed a Django REST framework–style layer: serializers, viewsets and routers that
turn models into a JSON API. An early draft planned it on gin and GORM. Since then go-painless
has its own ORM (ADR 0001), which knows every field's rules (`max_length`, `blank`, `null`,
`unique`, defaults) and Django's names. The library's only dependency is pgx, and every
dependency it adds lands in every user's project.

## Decision

The API layer reads its models from go-painless's ORM and serves them with the standard
library's `net/http`, using Go 1.22's routing patterns. A router, and a project's
`URLPatterns`, give an `http.Handler`. gin, chi and echo users mount that handler in one
line, such as `engine.Any("/api/*path", gin.WrapH(handler))`.

The ORM's tags already carry the validation rules gin's validator would have supplied, so gin
adds nothing the layer needs, and `net/http` adds no dependency.

## Consequences

- **We gain:** No new dependency. One source of field rules, shared by migrations, the ORM and
  the API. Any Go router can host the API.
- **We give up:** gin's helpers inside hooks: they get the `*http.Request` inside
  `rest.Request`. Middleware passes data to hooks through the request context, so gin's
  `c.Set` values are invisible unless the middleware also puts them there. Path routing and the
  trailing-slash redirect are ours to write and test.
- **Revisit when:** Users need middleware or routing features `net/http` lacks inside the API
  layer. An adapter package can add them without changing the core.

## Alternatives

- **gin:** a dependency in every user's project, and the library tied to one router.
- **net/http plus a gin adapter from the start:** two surfaces to build and test before anyone
  asked for the adapter.
