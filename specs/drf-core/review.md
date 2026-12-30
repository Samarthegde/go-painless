<!-- Written by Blueprint from the reviewer's report on 2026-12-30 17:09. Editing this file changes nothing. -->

# Review: drf-core

I ran `go vet ./... && test -z "$(gofmt -l .)"` and it is clean. `go test -race -count=1 ./...` passes in every package, and the database tests really ran, none skipped. I reproduced three problems with throwaway programs in the scratchpad and with `go test -overlay`, so no file in the repo was changed. The uncommitted `specs/drf-core/tasks.md` edit and the new `docs/adr/0005`–`0015` files appeared during the review. Another session made them, not me, and I did not review them.

## Must fix
- /mnt/nvme0n1p2/oss/go-painless/rest/router.go:372-386: the trailing-slash redirect is an open redirect.
  - **What happens:** it checks the *cleaned* path against the mux, but sends back the *raw* path in `Location`. On a bare `Router.Handler()`, the raw request line `GET //evil.example/../api/products` returned `301 Location: //evil.example/../api/products/`. Browsers read that as a link to evil.example.
  - **Why it matters:** this is the same class of bug as Django's CVE-2018-14574. `URLPatterns.Handler` is only safe because its outer mux cleans the path first (it answered 307 to `/api/products`). `Router` is public, and its doc comment shows serving it directly.
  - **Fix:** only redirect when `path.Clean(req.URL.Path)` equals `req.URL.Path`; otherwise let the mux do its own clean-path redirect. Or escape a leading `//` as Django's `escape_leading_slashes` does. Add a router test that sends that raw request line and asserts `Location` does not start with `//`.
- /mnt/nvme0n1p2/oss/go-painless/rest/hooks.go:290-291: `hookResult` ends with `rv.Interface().(time.Time)`, so a `Validate<Field>` hook on a `painless.Date` or `*painless.Date` field panics.
  - **What happens:** with `func (reviewDateSerializer) ValidateDay(r *Request, d painless.Date) painless.Date`, a valid POST to `/api/samples/` gave `500` and logged `interface conversion: interface {} is schema.Date, not time.Time`.
  - **Why it matters:** AC2 and requirements.md:210-212 promise a hook for every writable field, and AC14 adds Date as a field type.
  - **Fix:** return `rv.Interface()` for struct values (`setField` already takes both `time.Time` and `painless.Date`). Add hook tests on `Sample.Day` and `Sample.DayPtr` in rest/hooks_test.go.
- /mnt/nvme0n1p2/oss/go-painless/README.md:715-743: the "compared with DRF" list leaves out four of the deliberate differences that requirements.md:384-395 says the README lists:
  - lists with no ordering are ordered by primary key;
  - writes run in a transaction (DRF needs `ATOMIC_REQUESTS`);
  - the text after `JSON parse error - ` is Go's decoder message;
  - an unknown path gives a JSON 404 where Django shows an HTML page.

  AC11 ("differences from DRF are listed") is not met. Add one bullet for each. Also add that extra actions run outside a transaction, which today is only in the `Action` doc comment.
- /mnt/nvme0n1p2/oss/go-painless/specs/drf-core/requirements.md:76: the non-goal "Field types beyond what orm-core supports, and `painless.Date`" contradicts D12, AC14 and phase 5, which built `painless.Date`. A reader can't tell what was agreed. Remove "and `painless.Date`" from the non-goals.

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/rest/filters.go:348-356: for a hand-written `Serializer[T]` with no `ordering_fields`, `OrderingFilter` allows every model column. That includes columns the serializer never outputs, so clients can sort by hidden data, such as a token or an internal flag. The spec (requirements.md:363) says only fields the serializer outputs are allowed. Fall back to an empty list in that case and use only the `ordering` tag, or report a startup problem asking for `ordering_fields`.
- /mnt/nvme0n1p2/oss/go-painless/rest/router.go:161-178: two registrations can produce patterns that `http.ServeMux` rejects, and then `Handler()` panics instead of returning a problem. I reproduced it with `Register("a", vs-with-detail-action-C)` plus `Register("a/b", ...)`: `/api/a/b/{lookup}/{$}` conflicts with `/api/a/{lookup}/c/{$}`. That breaks AC3's "one error listing every problem". Recover around each `HandleFunc` in `build` and turn the panic into a `problem`, or refuse a prefix that nests under another registered prefix.
- /mnt/nvme0n1p2/oss/go-painless/rest/router.go:16-24 and rest/urls.go:291-296: `Settings` carries `DB` and `Prefix`, but `URLPatterns.Handler` rejects both. Two configuration modes share one struct, and the spec (requirements.md:256) lists only pagination, filter backends, `NoTrailingSlash` and the logger. Move `db` and `prefix` into `NewRouter`'s arguments so `Settings` is only `REST_FRAMEWORK`.
- /mnt/nvme0n1p2/oss/go-painless/rest/validate.go:53-63: every JSON body is parsed twice (`json.Unmarshal` into `probe`, then a `Decoder`), with no comment saying why. The probe only catches trailing data after the value. Decode once with `UseNumber`, then refuse trailing data with `if _, err := dec.Token(); err != io.EOF { return nil, parseError(...) }`.
- /mnt/nvme0n1p2/oss/go-painless/rest/filters.go:82: `msgFilterNullChars` duplicates `msgNullCharacters` (rest/fields.go:123), the same string under two names. Use one constant.
- /mnt/nvme0n1p2/oss/go-painless/rest/pagination.go:182: the silent cap at `math.MaxInt32` has no reason given. Add a comment saying why (it keeps `Offset`/`Limit` arithmetic and the SQL in range), or name it as a constant.
- /mnt/nvme0n1p2/oss/go-painless/rest/router.go:362 and rest/pagination.go:205: the API root and pagination links echo `req.Host` without checking it. Django checks the host against `ALLOWED_HOSTS` first. A forged Host header poisons the links (and any cache in front). At least add this to the README's differences, with advice to run behind a proxy that sets Host.
- /mnt/nvme0n1p2/oss/go-painless/specs/drf-core/tasks.md:132-133: "Not checked by you" tells the user to try `listed_on` and `sale_ends` through the API, but the example shop has no date fields. The example in requirements.md:96 (`ListedOn`, `Publish`) doesn't match examples/shop either, which has `SoldOut` and no dates. Either add a date field to `catalog.Product` (then run makemigrations) or reword both places to point at the tests.
- /mnt/nvme0n1p2/oss/go-painless/specs/drf-core/requirements.md:431-432: D2 still names `rest.Meta` and `rest.SerializerMeta`, which the D3 revision removed. Update it to the current names.

## Done well
- Input conversion follows DRF and Python closely, with each rule commented from DRF's source (`pythonInt`, `pythonFloat`, `decimalSuffix`, `parseDateTime` in rest/fields.go).
- Configuration mistakes are collected as `problem`s across tags, hooks, actions, declared fields and class attributes, with "did you mean" suggestions. They are reported together, as AC3 asks.
- The tests are strong. They compare full, hand-written bodies, count queries with the pgx tracer for the no-query-per-row claims, check rollback by counting rows and join rows, and run concurrent unique creates under `-race`.

Verdict: Changes needed
