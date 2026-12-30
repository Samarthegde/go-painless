<!-- Written by Blueprint from the reviewer's report on 2026-12-30 18:28. Editing this file changes nothing. -->

# Review: drf-core

I reviewed the whole branch at 0cb65d1, mostly that latest commit. It acts on the last review's Should fix: the `Serializer` example now refuses an empty name and one over 200 characters, and the `Serializer` doc comment gains a sentence about tag checks. I changed no repository files.

**What I ran:**
- `go vet ./... && test -z "$(gofmt -l .)"` is clean.
- `go test -race -count=1 ./...` passes in every package, and the working tree is clean.
- The examples have no `// Output:` line, so they never run under `go test`. I ran `ExampleURLPatterns`' configuration over a real table with a throwaway test loaded through `-overlay`, at /tmp/claude-1000/s/839016239400/scratchpad/ov9/probe_test.go. The new checks work:
  - 200 two-byte characters give 201, and 201 of them give 400 "Ensure this field has no more than 200 characters.". So counting runes is right.
  - The probe also found the gaps listed below.

## Must fix
- /mnt/nvme0n1p2/oss/go-painless/rest/serializer.go:72-75: the new doc sentence is wrong about `unique`. It says a hand-written serializer gets none of the tag checks, "unique" included, and that "a value the column refuses is a 500".
  - **What really happens:** `resource.answer` → `uniqueError` (rest/viewset.go:395, 615-631) runs for every serializer. A duplicate on a unique field is still a 400 under the model's field name. The project's own test proves it: /mnt/nvme0n1p2/oss/go-painless/rest/custom_test.go:101-102 expects `{"title": ["product with this title already exists."]}` from the hand-written `productOut`.
  - **Why it matters:** this sentence is the whole point of the commit, and it contradicts the test suite in a public doc comment. It also hides the thing a user really needs to know: the unique error comes back under the model's key (`title`), not the serializer's own key (`name`).
  - **Fix:** say what is true. Something like: "It gets none of the checks a ModelSerializer makes from the model's tags before saving (blank, max_length, unique), so it makes its own. A value the column refuses is a 500, except a unique violation, which is a 400 under the model's field name." While you are there, "answered as from any hook" is not exact either. `customWriter.write` (rest/viewset.go:516-523) puts plain messages under `non_field_errors`, where a `PerformCreate` raise gives a bare list. Say "under non_field_errors, as from Validate".

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/rest/example_serializer_test.go:39-41, 51-56: the comment says `ToInternal` "checks what Book's tags would", but it does not yet do what DRF's `CharField` or this project's `stringValue` (/mnt/nvme0n1p2/oss/go-painless/rest/fields.go:193-215) do. I saw each of these in the probe:
  - `{"name": "   "}` gives 201 and stores three spaces. `{"name": "  Dune  "}` is stored untrimmed. DRF trims (`trim_whitespace=True`) and answers "This field may not be blank.", and so does the ModelSerializer here.
  - `{"name": "a\u0000b"}` gives `500 {"detail":"A server error occurred."}`, because Postgres refuses NUL bytes. That is exactly the 500 the new doc sentence warns about. `stringValue` refuses NUL for this reason.
  - `{"name": null}` gives "This field is required." on POST, and on PATCH it is silently ignored with 200. DRF answers "This field may not be null." in both cases.
  - **Why it matters:** this is the only `rest.Serializer` example `go doc` shows, and the comment tells users it is the model to copy.
  - **Fix:** trim with `strings.TrimSpace` before the blank and length checks, and store the trimmed value. Refuse a string containing `\x00` with DRF's "Null characters are not allowed.". Or, if the example should stay short, change the comment to "checks blank and max_length" and drop the claim that it matches the tags.
- /mnt/nvme0n1p2/oss/go-painless/rest/example_serializer_test.go:50: `case in.Name == nil:` is an empty case that only exists to fall out of the switch. A reader can easily take it for a mistake. Either add a short comment (`// PATCH without name: keep the title`), or write the checks as `if in.Name == nil { if r.Action != "partial_update" { Raise(...) }; return }` followed by plain `if` checks. The second form also makes the trimming fix above easier to add.
- /mnt/nvme0n1p2/oss/go-painless/rest/example_serializer_test.go:53-54: the limit 200 appears twice in the code and once in the comment, apart from the `max_length=200` tag on line 18. Use a named constant (`const maxTitle = 200`) for the check and the message, so the example does not teach users to copy magic numbers.

## Done well
- Counting with `utf8.RuneCountInString` matches DRF's character-based `max_length` and the library's own `stringValue`. The probe confirmed that 200 multi-byte characters are accepted and 201 are refused.
- The messages are DRF's exact strings, and `FieldError("name", ...)` uses the serializer's own JSON key rather than the model's `title`, which is right for a hand-written serializer.
- The required-on-create, optional-on-PATCH logic from the previous fix is kept, and still matches the test serializer in /mnt/nvme0n1p2/oss/go-painless/rest/custom_test.go:30-44.

Verdict: Changes needed

The one Must fix is a doc comment that contradicts the library's behaviour and its own test. No library code or acceptance criterion is affected, and fixing it means rewording one sentence.
