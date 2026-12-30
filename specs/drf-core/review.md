<!-- Written by Blueprint from the reviewer's report on 2026-12-30 18:31. Editing this file changes nothing. -->

# Review: drf-core

I reviewed the whole branch at 7f59b8d, mostly the latest commit. That commit acts on the last review (specs/drf-core/review.md). It rewrites the `Serializer` doc comment, and `BookOut.ToInternal` in the example now trims the name and refuses blank, too-long and NUL names, with the limit in a named constant `maxTitle`. I changed no repository files.

**What I ran:**
- `go vet ./... && test -z "$(gofmt -l .)"`: clean.
- `go test -race -count=1 ./...`: passes in every package, and the working tree is still clean afterwards.
- The examples have no `// Output:` line, so `go test` never runs them. I ran the example's configuration (`ExampleURLPatterns` with `BookViewSet`/`BookOut`) over a real table, using a throwaway test loaded through `-overlay`: /tmp/claude-1000/s/839016239400/scratchpad/ov10/probe_test.go. The output is in /tmp/claude-1000/s/839016239400/scratchpad/ov10/out.txt.
  - `"   "` and `"\t\n"` give 400 `{"name":["This field may not be blank."]}`.
  - `"  Dune  "` is stored as `"Dune"`.
  - `"a\u0000b"` gives 400 `"Null characters are not allowed."` (it was a 500 before).
  - 200 characters with spaces around them give 201. 201 two-byte characters give 400 with the max_length message.
  - On PATCH: `"  "` gives 400, `"  Emma "` is stored as `"Emma"`, and `{}` keeps the title. `PUT {}` gives 400 required.
  - `restock` gives 202.
- I checked the new doc sentences against the code. `customWriter.write` (rest/viewset.go:516-523) sends a plain `ValidationError` through `asSerializerError`, so it lands under `non_field_errors`. `resource.answer` → `uniqueError` (rest/viewset.go:395, 615-631) applies to every serializer. The last review's Must fix is fixed and the doc is now accurate, apart from the small gap below.

## Must fix
None

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/rest/serializer.go:74-76: two small inaccuracies in the new doc comment.
  - "so it makes its own" reads as if the library made the checks itself. It means the user has to write them. Say "so it must make its own".
  - "a unique violation, which is a 400 under the model's field name" is true only for a single `unique` field. For a `UniqueTogether` set, `uniqueError` answers under `non_field_errors` (viewset.go:626-629).
  - Fix: "...a 400 under the model's field name, or under non_field_errors for a UniqueTogether set."
- /mnt/nvme0n1p2/oss/go-painless/rest/example_serializer_test.go:43-55: the comment now says "Like DRF's CharField", but `{"name": null}` still differs from DRF.
  - The last review raised this and the commit did not change it.
  - On POST it gives "This field is required." On PATCH it is silently ignored with 200. DRF answers "This field may not be null." in both cases.
  - The cause is that `Decode` into `*string` cannot tell null apart from a missing key.
  - Fix, either one:
    - Check presence first: `if v, sent := r.Data.(map[string]any)["name"]; sent && v == nil { rest.Raise(rest.FieldError("name", "This field may not be null.")) }`.
    - Or keep the code and narrow the comment to what it really does: "it trims the name and refuses one that is blank, longer than maxTitle or holding a NUL".

## Done well
- `ToInternal` now has one plain `if` per rule, after an early `return` for a PATCH without `name`. That replaces the empty `case`, and it reads in the same order as `stringValue` (rest/fields.go:193-215): trim, then blank, max_length and NUL.
- `maxTitle` names the limit once, and the message is built from it with `fmt.Sprintf`, so the example no longer teaches copying magic numbers.
- The `Serializer` doc now matches what the router does, which I traced in the code and saw in the probe: `FieldError` under its field, `ValidationError` under `non_field_errors`, plain errors as 500, and unique violations as 400.

Verdict: Ready
