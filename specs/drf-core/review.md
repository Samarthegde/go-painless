<!-- Written by Blueprint from the reviewer's report on 2026-12-30 18:36. Editing this file changes nothing. -->

# Review: drf-core

I reviewed the branch at 0dd768b. I read the spec, tests.md and tasks.md, and the core `rest` files: router, viewset, serializer, validate, fields, hooks, errors, raise, request, render, urls, resource, pagination, filters, commands, the start of declared.go, and q.go. I spent most time on the last five commits, which change the doc-comment examples and the "blank name" check in `BookOut.ToInternal`. I changed no repository files.

**What I ran**
- `go vet ./... && test -z "$(gofmt -l .)"`: clean.
- `go test -race -count=1 ./...`: passes in every package.
- **The example itself.** `go test` never runs the examples, because they have no `// Output:` line. So I ran `BookViewSet`/`BookOut` over a real table with a throwaway test loaded through `-overlay`. The test is /tmp/claude-1000/s/839016239400/scratchpad/probe/probe_test.go. `git status` was clean afterwards. Results:
  - POST `"   "` and `""` give 400 `{"name":["This field may not be blank."]}`.
  - POST `"  Dune  "` gives 201 and stores `"Dune"`.
  - POST `"a\u0000b"` gives 400 `"Null characters are not allowed."`.
  - POST with 201 `é` characters gives 400 with the max_length message.
  - POST with an empty body gives 400 `{"non_field_errors":["No data provided"]}`.
  - PATCH `{}` gives 200 and keeps the title. PATCH `" \t"` gives 400 blank.
  - PUT `{}` gives 400 required.
  - `restock` gives 202.
  - The blank-name fix works as its comment says.

## Must fix
None

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/rest/example_serializer_test.go:46-68: no automated test runs this code.
  - **The problem:** `ExampleSerializer` has no `// Output:` line, so `go test` only compiles it. `BookOut.ToInternal` now checks four things: required, blank after trimming, max length and NUL. Three of the last four commits changed it, and each change was checked only by a one-off probe like mine.
  - **Why it matters:** the doc comments of `Serializer`, `Request.Decode` and `Response` send readers to this example. A broken version would teach the mistake and nothing would catch it.
  - **The fix:**
    1. Add `rest/export_test.go` (package `rest`) with `var TestModels = testModels`.
    2. Add a test in package `rest_test`. It calls `painless.Setup(painless.App("shop", rest.TestModels()...), painless.App("library", Book{}))` and restores the shop-only registry in `t.Cleanup`. This is safe because no test in `rest` uses `t.Parallel`.
    3. In that test, create `library_book` and call the `BookViewSet` router with `httptest`. Assert the cases listed above.
- /mnt/nvme0n1p2/oss/go-painless/rest/example_test.go:16-29: `ExampleURLPatterns` uses `BookViewSet` and `Book`, which are defined in a different file, example_serializer_test.go.
  - **The problem:** pkg.go.dev shows this example as its function body only. A reader sees `&BookViewSet{}` with no definition.
  - **The fix:** add "BookViewSet and Book are the Serializer example's" to its comment. Or register `rest.Resource[Book](...)` in both includes, so the example needs nothing from the other file.

## Done well
- `ToInternal` now trims before the blank check, then checks max_length and NUL. That is the same order as the library's own `stringValue` (/mnt/nvme0n1p2/oss/go-painless/rest/fields.go:194-222), so whitespace-only names get the blank 400.
- The `Serializer` doc (/mnt/nvme0n1p2/oss/go-painless/rest/serializer.go:68-77) now matches the code. `uniqueError` (/mnt/nvme0n1p2/oss/go-painless/rest/viewset.go:615-631) puts a single unique field's error under its name and a `UniqueTogether` error under `non_field_errors`. `customWriter.write` (viewset.go:516-523) moves plain `ValidationError` messages under `non_field_errors`.
- Error handling is in one place:
  - `asValidationErrors` (/mnt/nvme0n1p2/oss/go-painless/rest/errors.go:314-338) applies DRF's "Invalid input." to every error that reaches the client.
  - `handler.run` (/mnt/nvme0n1p2/oss/go-painless/rest/router.go:331-365) logs the stack only for server errors and never sends internals.

Verdict: Ready
