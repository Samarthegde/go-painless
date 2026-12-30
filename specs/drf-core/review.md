<!-- Written by Blueprint from the reviewer's report on 2026-12-30 18:02. Editing this file changes nothing. -->

# Review: drf-core

I reviewed the whole `drf-core` branch at bffc3fa, not only the changes since the last review. The working tree is clean and I changed no files.

**What I ran:**
- `go test -race -count=1 ./...` passes in every package.
- `go vet ./... && test -z "$(gofmt -l .)"` is clean.
- A `-v` run of `rest`, `examples/...` and the root package shows no skipped tests, so the database tests really ran.
- `makemigrations --check` on the example shop prints "No changes detected".
- I read DRF's current `request.py` and `settings.py` from GitHub to check one parity point. An empty body really gives `DEFAULT_MISSING_DATA = None`, so `{"non_field_errors": ["No data provided"]}` is right.
- I confirmed two of the findings below with a scratch test run through `go test -overlay`. The file is /tmp/claude-1000/s/839016239400/scratchpad/ov2/probe_test.go.

**The last review's items are done:**
- `ValidationError()` and `FieldError(f)` with no message now carry "Invalid input.".
- `asValidationErrors` also fills in "Invalid input." for a `&ValidationErrors{}` built by hand. Because every place that reads an error goes through it, `runFieldHooks` can no longer drop the error and save the object.
- `TestValidationErrorWithoutMessage` checks the full body for `ValidateTitle`, `Validate` and `PerformCreate`, and counts rows to prove nothing was saved.
- The NUL check in `SearchFilter` now runs before the early return for no `search_fields`, and a test covers a viewset without them.
- The spec's error table, the AC6 plan in tests.md, the `Messages` comment and the README all describe the new error shapes.

## Must fix
None

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/rest/errors.go:77-78: a field with an empty message list is sent as `null`. `Fields` is exported, so a hook can raise `&rest.ValidationErrors{Fields: map[string][]string{"price": nil}}` (a `Validate<Field>` hook can too, through `runFieldHooks`). The probe got `400 {"price":null}`. DRF sends `{"price": []}`, and a client that expects a list per field can break on `null`. Fix: write `out[name] = append([]string{}, msgs...)`, as `body()` already does for `Messages` on line 74. Add a case to `TestWriteError` expecting `{"price": []}`.
- /mnt/nvme0n1p2/oss/go-painless/rest/declared.go:335-337: `relatedObject` calls `Fetch` on a copy of the `ForeignKey`, so the loaded object is never kept on the model. Every declared field, and every step of its source, fetches the same row again. With `productNamesSerializer` (four declared fields through `category`), one retrieve sent 8 queries. DRF sends about 4, because Django keeps `product.category` once it has loaded it. Lists are not affected (they use `SelectRelated`), so AC13 still holds. Retrieve, create, update and partial_update pay for it. Fix: `obj` is addressable, so call `fv.Addr().MethodByName("Fetch")` in place of the `reflect.New` copy. `Get()` already ignores a cached object whose id no longer matches. Add a query-count check for retrieve to `TestDeclaredFieldsListWithoutQueryPerRow`.
- /mnt/nvme0n1p2/oss/go-painless/rest/validate.go:47-48: the 415 detail formats the client's `Content-Type` with `%q`, which escapes inner quotes and non-ASCII characters. So `text/plain; charset="utf-8"` comes back as `Unsupported media type "text/plain; charset=\"utf-8\"" in request.`. DRF puts the raw value inside plain quotes. Fix: `fmt.Sprintf("Unsupported media type \"%s\" in request.", contentType)`, plus a `TestRequestBodyErrors` case with a quoted parameter.

## Done well
- Raising and recovering is kept narrow and safe:
  - `catch` re-panics anything that isn't a `raise`.
  - `handler.run` re-panics `http.ErrAbortHandler`.
  - A joined error counts as a validation error only when every part is one.
  - Plain errors and panics become a logged 500 whose body never shows internals.
- The parity work follows DRF's and Django's source closely, with comments that say which rule each line copies: Python's `int()` and `float()` grammar, `smart_split`, `_positive_int`, django-filter's `BooleanWidget` and `ModelChoiceField`.
- The tests compare full bodies written by hand, and they check side effects:
  - row and join-row counts after rollbacks;
  - the table still exists after SQL-looking lookups and searches;
  - query counts for lists;
  - concurrent creates that must give exactly one 201 and never a 500.

Verdict: Ready

The three should-fix items are small DRF-parity and query-count improvements. None of them breaks an acceptance criterion, so none blocks the merge.
