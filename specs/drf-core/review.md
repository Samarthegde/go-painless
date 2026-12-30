<!-- Written by Blueprint from the reviewer's report on 2026-12-30 18:16. Editing this file changes nothing. -->

# Review: drf-core

I reviewed the whole branch at 657881b, focusing on that latest commit, which moves the doc-comment code blocks into Example functions. I changed no repository files.

**What I ran:**
- `go vet ./... && test -z "$(gofmt -l .)"` is clean.
- `go test -race -count=1 ./...` passes in every package.
- I rendered the three new examples with `go/doc`, the way pkg.go.dev shows them. The throwaway program is /tmp/claude-1000/s/839016239400/scratchpad/exdoc/main.go.
  - `Serializer` is a whole-file example and can be played.
  - `Response` can be played.
  - `URLPatterns` can't be played. Its displayed code is only the function body, which calls `libraryURLs` and `catalogURLs`, and the reader never sees those two functions.
- I spot-checked tests.md edge cases against the tests. All of these exist: `[1, 1]` stored once, `Not` keeping NULL rows, `Must(5, nil)`/`Check(nil)`, the SQL-looking lookup and search, `charset=utf-8`, `featured/publish`, port in use, `page_size=0`, `offset=-3`, and `name:"categoryName"`.

The rest of the branch is as the sixth review left it, and nothing in this commit changes library behaviour.

## Must fix
- /mnt/nvme0n1p2/oss/go-painless/rest/example_serializer_test.go:39-45: the `Serializer` example's `ToInternal` refuses every PATCH. A partial update that leaves out `name` (`PATCH {}`, or any body without `name`) gets `{"name": ["This field is required."]}`.
  - **Why it matters:** this is now the only example `go doc` shows for `rest.Serializer`, so users will copy it. The project's own test serializer handles PATCH correctly (`rest/custom_test.go:22,33-44`: a `*string` field and `partial := r.Action == "partial_update"`), but the example dropped that.
  - **Fix:** declare `Name *string`. Raise the required error only when `in.Name == nil && r.Action != "partial_update"`. Set `b.Title = *in.Name` only when `in.Name != nil`. Mention the partial case in the comment on `ToInternal`.

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/rest/example_test.go:22-48: `ExampleURLPatterns` has two problems.
  - **Hidden helpers:** pkg.go.dev shows only its body, so the reader sees `rest.Include("api/", libraryURLs)` without seeing what an app's URLs function is. That was the most useful part of the old doc-comment snippet.
  - **Fails as written:** it never calls `painless.Setup`, so the program would stop at `urls.Handler` with "painless: no models are registered".
  - **Fix:** write the app URLs inline as function literals, `rest.Include("api/", func(router *rest.Router) { router.Register("books", &BookViewSet{}) })`, and call `painless.Setup(painless.App("library", Book{}))` before `Connect`, as `ExampleSerializer` and the root `example_test.go` do.
- /mnt/nvme0n1p2/oss/go-painless/rest/example_test.go:16-20: `ExampleResponse` builds a struct literal and checks `fmt`'s printing of it (`202 map[status:queued]`).
  - **Why it matters:** that output exercises no code in `rest`, and the example doesn't show the action its comment describes. The commit message's claim that the output is checked overstates what this proves.
  - **Fix:** put the action in the whole-file example: add ``_ rest.Action `action:"Restock" detail:"true" methods:"post"` `` to `BookViewSet`, and a method `func (v *BookViewSet) Restock(r *rest.Request) rest.Response` that returns `rest.Response{Status: http.StatusAccepted, Data: ...}`. Then delete `ExampleResponse` and point `Response`'s doc comment (`rest/errors.go:189-191`) at that example.
- /mnt/nvme0n1p2/oss/go-painless/rest/serializer.go:70-72: the edited doc comment was not re-wrapped. Line 71 runs to about 90 characters while its neighbours wrap at about 76. Re-wrap the paragraph.

## Done well
- Following the user's choice, the doc-comment code blocks that were flagged are now Example functions, so the compiler checks them. `ExampleSerializer` is a real whole-file example: it can be played and shows the model, the serializer, the viewset and its registration together.
- The examples follow the root package's `example_test.go` pattern (`Setup`, `Connect`, `log.Fatal`, no `// Output:` for examples that need a database), so they fit the project.
- The rest of the feature remains well proven: every tests.md edge case I sampled has a test that compares full bodies, and the race suite is green.

Verdict: Changes needed
