<!-- Written by Blueprint from the reviewer's report on 2026-12-30 18:19. Editing this file changes nothing. -->

# Review: drf-core

I reviewed the whole branch at 8141c6f, mostly the latest commit. That commit acts on the last review: it fixes PATCH in the `Serializer` example, writes the URL functions inline, replaces `ExampleResponse` with a `Restock` action, and rewraps a doc comment. I changed no repository files.

**What I ran:**
- `go vet ./... && test -z "$(gofmt -l .)"` is clean.
- `go test -race -count=1 ./...` passes in every package.
- The examples have no `// Output:` line, so they compile but never run. I ran them myself with a throwaway test loaded through `go test -overlay`. It is /tmp/claude-1000/s/839016239400/scratchpad/ov8/probe_test.go. It builds `ExampleURLPatterns`' configuration over a real table and sends requests:
  - `GET /api/` lists `books` and `catalog`.
  - `POST {"name":"Dune"}` gives 201, and `POST {}` gives 400 `{"name":["This field is required."]}`.
  - `PATCH {}` gives 200 with nothing changed, and `PUT {}` gives 400.
  - `POST /api/books/1/restock/` gives 202 `{"id":1,"status":"restock queued"}`, and `/99/restock/` gives 404 `No Book matches the given query.`.
  - `POST /api/catalog/` gives 405.

  So the last review's Must fix (PATCH) is really fixed, and both examples pass the startup checks.
- I checked that nothing still refers to the deleted `ExampleResponse`, `libraryURLs` or `catalogURLs`. The `catalogURLs` in `urls_test.go` is a separate test helper. `go doc` for `Response`, `Request.Decode` and `URLPatterns` now points at the examples.

## Must fix
None

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/rest/example_serializer_test.go:44-46: the PATCH fix dropped the old check that refused an empty name. The example's `ToInternal` now stores whatever name is sent.
  - `{"name": ""}` gives 201 and saves an empty title, although `Book.Title` has no `blank`. A ModelSerializer, or the example before this commit, would answer 400 "This field may not be blank.".
  - A 201-character name gives `500 {"detail":"A server error occurred."}`, because Postgres refuses it (`value too long for type character varying(200)`). I saw both in the probe.
  - **Why it matters:** this is the only example `go doc` shows for `rest.Serializer`, so users will copy it. The `Serializer` doc comment (/mnt/nvme0n1p2/oss/go-painless/rest/serializer.go:68-72) never says that a hand-written serializer gets none of the model's `painless` tag checks (`blank`, `max_length`, the unique checks made before saving).
  - **Fix:**
    - In the `case in.Name != nil` branch, raise `rest.FieldError("name", "This field may not be blank.")` when `*in.Name == ""`, as DRF's `CharField` does.
    - Add one sentence to the `Serializer` doc: a hand-written serializer must check what the model's tags would (`blank`, `max_length`), because a value the column refuses is a 500.

## Done well
- The PATCH fix matches the project's own test serializer (/mnt/nvme0n1p2/oss/go-painless/rest/custom_test.go:33-44): a `*string` field, and the field is required only when `r.Action != "partial_update"`. The comment on `ToInternal` explains why.
- `ExampleResponse` only printed a struct literal. The `Restock` action that replaces it really shows how `rest.Response` is used: the `_ rest.Action` tag, `v.GetObject(r)`, and `Status: http.StatusAccepted`. I confirmed it gives 202, and 404 for a missing id.
- `ExampleURLPatterns` now shows an app's URLs function inline and calls `painless.Setup` before `Handler`, so the program would work as written. Its handler serves both apps under one API root.

Verdict: Ready

The one Should fix improves the example and the `Serializer` doc comment and does not change library behaviour. No acceptance criterion is affected, so it does not block the merge.
