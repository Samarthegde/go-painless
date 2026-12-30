<!-- Written by Blueprint from the reviewer's report on 2026-12-30 17:38. Editing this file changes nothing. -->

# Review: drf-core

I reviewed the `drf-core` branch at ad26572. The only uncommitted change is `specs/drf-core/review.md`. I changed no files. Checks I ran:
- `go vet ./... && test -z "$(gofmt -l .)"` is clean.
- `go test -race -count=1 ./...` passes in every package. A `-v` run of `rest`, `examples/...` and the root package skipped no tests, so the database tests really ran.
- `makemigrations --check` on the example prints `No changes detected`.
- `manage help` lists runserver and startapp.
- `runserver` without `DATABASE_URL` says so and exits 1.

Every item from the second review is fixed in ad26572:
- one `absoluteURL` helper for the API root and pagination links;
- the README's notes on https, server errors and the 409;
- the corrected `fieldValue` and `ModelSerializer` doc comments;
- the AGENTS.md exception for `GetSerializer`.

One DRF-parity bug is left. Earlier reviews missed it.

## Must fix
- /mnt/nvme0n1p2/oss/go-painless/rest/errors.go:65-74 (`ValidationErrors.body`) and /mnt/nvme0n1p2/oss/go-painless/rest/render.go:53-56 (`clientResponse`): a message-only `rest.ValidationError("x")` raised outside serializer validation is answered `400 {"non_field_errors": ["x"]}`. DRF answers `400 ["x"]`.
  - **Where it happens:** in an extra action, in `PerformCreate`/`PerformUpdate`/`PerformDestroy`, in `GetQueryset`, and in `SearchFilter`'s null-character check (/mnt/nvme0n1p2/oss/go-painless/rest/filters.go:224-226).
  - **Why DRF differs:** DRF wraps messages in `non_field_errors` only inside `serializer.is_valid()`, through `as_serializer_error`. Anywhere else, `ValidationError("x")` has the list `["x"]` as its detail, and `exception_handler` sends that list as the body.
  - **Why it matters:** D5 and ADR 0009 promise identical bodies. requirements.md:382-383 says hooks and actions raise "like raising DRF exceptions". The README doesn't list this as a difference.
  - **The test pins our output, not DRF's.** /mnt/nvme0n1p2/oss/go-painless/rest/actions_test.go:183 expects `{"non_field_errors": ["Bad helper."]}`, although AGENTS.md says expected values come from Django's behaviour.
  - **Fix:**
    1. Render a `ValidationErrors` that has `Messages` and no `Fields` as a JSON array.
    2. Make every serializer-side source put its messages under `NonFieldErrors` explicitly, as DRF's `as_serializer_error` does:
       - `asObject` in /mnt/nvme0n1p2/oss/go-painless/rest/validate.go:79-88 ("No data provided", "Invalid data...");
       - `checkUniqueTogether` (validate.go:201);
       - `uniqueError` in /mnt/nvme0n1p2/oss/go-painless/rest/viewset.go:623;
       - `runValidate` in /mnt/nvme0n1p2/oss/go-painless/rest/hooks.go:242-246, by wrapping its call in `catch`;
       - `customWriter.write`'s `ToInternal` call in /mnt/nvme0n1p2/oss/go-painless/rest/viewset.go:516-519. A plain DRF `Serializer`'s `validate` is wrapped the same way.
    3. Change actions_test.go:183 to expect `["Bad helper."]`.
    4. Add tests for a `PerformCreate` raise (expect `["..."]`) and for `?search=a%00b` (expect `["Null characters are not allowed."]`).

    If the team would rather keep the current shape, record it as a deliberate difference in requirements.md (lines 385-396) and in the README's "compared with DRF" list instead.

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/rest/validate.go:24-38: bodies over 2.5 MiB get `413 {"detail": "Request body exceeded 2621440 bytes."}`.
  - **Why it matters:** DRF reads the request stream and has no such limit, and Django's `DATA_UPLOAD_MAX_MEMORY_SIZE` check gives a 400 HTML page. The limit is a good safety measure and is tested (validate_test.go:109-117). But neither requirements.md nor the README's differences mention it, so a client sending large JSON would be surprised.
  - **Fix:** add a README bullet, such as "Request bodies are limited to 2.5 MiB (Django's DATA_UPLOAD_MAX_MEMORY_SIZE); a larger one gets 413 {"detail": ...}". Also add it to requirements.md's deliberate differences.

## Done well
- **Redirects and links:** the trailing-slash redirect only fires for a clean path (/mnt/nvme0n1p2/oss/go-painless/rest/router.go:415). Links now come from one `absoluteURL` helper (router.go:399-406), and the README explains its Host and https behaviour.
- **Input conversion:** it follows DRF and Python closely, and each rule says which DRF or Django code it copies (`pythonInt`, `pythonFloat`, `decimalSuffix`, `parseDateTime`, `parseDate` in /mnt/nvme0n1p2/oss/go-painless/rest/fields.go). django-filter's form-field rules are copied the same way in filters.go:115-202.
- **Tests:** they compare full, hand-written JSON bodies and check key order where DRF fixes it (pagination_test.go:80). They count queries with the pgx tracer for the no-query-per-row claims, check rollbacks by counting rows and join rows, and run concurrent unique creates under `-race`.

Verdict: Changes needed
