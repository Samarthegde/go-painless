# 13. Lay projects out like Django, with runserver and startapp in manage.go

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D10
- **Replaces:** Nothing

## Context

Django developers know where things go: each app has `models.py`, `serializers.py`,
`views.py` and `urls.py`; the project has `urls.py` and `settings.py`; `manage.py runserver`
serves it and `startapp` makes an app. go-painless already had a `manage.go` (`Manage`) for
migrations.

## Decision

- Each app's package has `models.go`, `serializers.go`, `views.go` and `urls.go`, whose
  `URLs(router *rest.Router)` registers its viewsets.
- The project's `urls.go` is `rest.URLPatterns(rest.Include("api/", catalog.URLs), ...)`, with
  one router and API root per prefix, and its `settings.go` holds `rest.Settings`, the
  `REST_FRAMEWORK`.
- `painless.Manage` accepts commands as well as apps (`painless.Command`), and
  `rest.Commands(urls, settings)` adds `runserver [addr]` and `startapp <name>`, with Django's
  startup lines, system checks, unapplied-migrations warning and refusals.
- `URLs.Handler(db, settings)` gives the `http.Handler` for mounting elsewhere.

## Consequences

- **We gain:** The files and commands a Django developer expects, and no `main()` to write
  for a server.
- **We give up:** manage.go imports `rest` in API projects. The layout is a convention, not
  enforced. `startapp` writes empty starters, not generated code. `runserver` doesn't reload
  on changes.
- **Revisit when:** A server needs more than an address (TLS, timeouts, graceful-shutdown
  settings); the project then builds its own `http.Server` around `Handler`.

## Alternatives

- **`rest.Run` in a separate `cmd/api` main:** one more entry point than Django has.
