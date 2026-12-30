<!-- Written by Blueprint from the reviewer's report on 2026-12-30 17:45. Editing this file changes nothing. -->

# Review: drf-core

I reviewed the `drf-core` branch at 434121a. The working tree is clean, and I changed no files.

**Checks I ran:**
- `go vet ./... && test -z "$(gofmt -l .)"` is clean.
- `go test -race -count=1 ./...` passes in every package.
- A `-v` run of `rest`, `examples/...` and the root package shows 0 skipped tests, so the database tests really ran.

**The previous review's items:**
- The must-fix is done correctly in 1517f6e. A `ValidationError` raised outside the serializer is now sent as a plain list (`["x"]`). Serializer-side errors still go under `non_field_errors`. These sources were moved over: `asObject`, the unique_together check before saving and on a race, `runValidate`, and `ToInternal`.
- The 2.5 MiB note is in the README (434121a). It is only in the README because the user chose that, so I don't flag its absence from requirements.md.

I found one new bug with a test I ran through `go test -overlay`. The test file is /tmp/claude-1000/s/839016239400/scratchpad/ov/probe_test.go.

## Must fix
- /mnt/nvme0n1p2/oss/go-painless/rest/hooks.go:224-233, with /mnt/nvme0n1p2/oss/go-painless/rest/errors.go:101-103 and :110-112: if a `Validate<Field>` hook calls `rest.Raise(rest.ValidationError())` with no message, the error is lost and the write still succeeds.
  - **What happens:** `runFieldHooks` merges nothing into `invalid`, because there are no messages and no fields. Then it does `continue`, which also drops the field's value. So `write` finds no errors and saves.
  - **Reproduced:** a `ValidateTitle` that raises `ValidationError()` for `"bad"`. `POST {"title": "bad", ...}` returned `201` and saved a product with `"title": ""`, although that field is required and not blank.
  - **The same mistake elsewhere:** raised from `PerformCreate` or an action it gives `400 []`, and from `Validate` it also gives `400 []`. DRF uses its default detail, "Invalid input.", in these cases. So it would answer `["Invalid input."]` and `{"non_field_errors": ["Invalid input."]}`.
  - **Why it matters:** a hook that refuses input ends up saving bad data, with no error shown. It also breaks AC2 and D5 (DRF's messages and shapes).
  - **Fix:**
    1. In `ValidationError` and `FieldError`, when `messages` is empty, use `[]string{"Invalid input."}`. That is DRF's `ValidationError.default_detail`.
    2. In `runFieldHooks`, if a raised `ValidationErrors` still has neither messages nor fields, put `"Invalid input."` under the field rather than `continue`.
  - **Tests to add:** `ValidationError()` raised from a `Validate<Field>` hook (expect `400 {"title": ["Invalid input."]}` and no new row), from `Validate` (expect `{"non_field_errors": ["Invalid input."]}`) and from `PerformCreate` (expect `["Invalid input."]`).

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/specs/drf-core/requirements.md:371-380 and /mnt/nvme0n1p2/oss/go-painless/specs/drf-core/tests.md:168-197: neither the spec's error table nor the AC6 test plan records the new body shape. A `ValidationError` raised in an action, a `Perform*` hook or a filter is now answered as a plain list (`400 ["Closed."]`). Clients see this shape, and tests.md is meant to list every behaviour that is proven.
  - Add a row to the error table, such as "Validation raised outside a serializer | 400 | `["Closed."]`".
  - Add an expectation under AC6 pointing at `TestValidationErrorOutsideTheSerializer` and `TestActionErrors`.
  - Update the `Messages` field comment in /mnt/nvme0n1p2/oss/go-painless/rest/errors.go:49-50, which still only explains `Validate<Field>`. Say that alone these messages are a list, and that from `Validate` or `ToInternal` they go under `non_field_errors`.
- /mnt/nvme0n1p2/oss/go-painless/rest/filters.go:220-226: `SearchFilter` checks for a NUL only after returning early when the viewset has no `search_fields`.
  - DRF's `filter_queryset` runs `get_search_terms` first. That is a `CharField` validation, so `?search=a%00b` gets `400 ["Null characters are not allowed."]` even with no search fields. Here it returns the list unfiltered.
  - Fix: move the NUL check above the `len(view.SearchFields) == 0` early return. Extend the `?search=a%00b` case in filters_test.go to a viewset with no `search_fields`.

## Done well
- The list versus `non_field_errors` split follows DRF's `as_serializer_error`. Messages get moved only where a serializer validates (`runValidate` at hooks.go:242-252 and `customWriter.write` at viewset.go:516-523). This is done by catching and re-raising, so plain errors still become 500s.
- The new tests compare full, hand-written bodies, and they cover every path:
  - an action's helper;
  - `PerformCreate`, with a row count proving the rollback;
  - a hand-written `ToInternal`;
  - `?search=` with a NUL.

  An existing HTTP test still pins `{"non_field_errors": ["Sold out."]}` for `Validate`.
- The error tests (errors_test.go:31-40) call the real `writeError`, `asSerializerError` and `errors.Join` code, not a copy of the logic.

Verdict: Changes needed
