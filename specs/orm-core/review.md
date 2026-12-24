<!-- Written by Blueprint from the reviewer's report on 2026-12-24 17:05. Editing this file changes nothing. -->

# Review: orm-core

This is the eighth review. I read the spec files (requirements.md, tests.md, tasks.md and the seventh review.md) and all of these:
- Root package: atomic.go, atomic_test.go, example_test.go, db.go, save.go, errors.go, queryset.go, sqlbuild.go, lookups.go, scan.go, raw.go, relations.go, prefetch.go, selectrelated.go, model.go, app.go, manage.go
- Migrations: migrate/executor.go

I changed no files.

**What I ran:**
- `go vet ./... && test -z "$(gofmt -l .)"`: passes.
- `go test -count=1 -v ./...`: every package passes against a real Postgres. There are no SKIP or FAIL lines: 175 top-level tests, 241 counting subtests. That matches the numbers tasks.md now claims, and the new `TestAtomicReportsAFailedRollback` is among them.
- I tried to read `.blueprint/state.json` to confirm the spec was accepted again, but a hook blocked it ("its state is changed only by the user's own messages"). Two things suggest it was accepted: the tests ran without the code-lock error the seventh review hit, and tasks.md records the D1 re-acceptance.

**What changed since the seventh review:** only atomic_test.go (17:03) and tasks.md (17:04). No production code changed.
- The seventh review's Must fix (the spec edited after acceptance) is resolved by the user's re-acceptance, and the test run has now been redone on the current code.
- Its Should fix (no test for a failed rollback) is now covered.

## Must fix
None

## Should fix
- /mnt/nvme0n1p2/oss/go-painless/atomic.go:8-11 and 22-24: the doc comment says that when fn fails "the error [is] returned". It does not say that a failed rollback is joined to that error, or that a failed rollback after a panic is dropped. Both behaviours are now part of the contract and are tested.
  - Today this is explained only by the comment inside the defer, which is hard to read ("the returned error, and a rollback failure in it, only reach the caller when fn returned").
  - Callers who compare with `err == myErr` instead of `errors.Is` will miss their error in the rare failed-rollback case.
  - Fix: add to the doc comment: "If the rollback also fails, the error returned joins fn's error and the rollback's, so test it with errors.Is. After a panic, a rollback failure is not reported." Then cut the defer comment down to one line, such as "Roll back unless committed; a panic continues after this."
- /mnt/nvme0n1p2/oss/go-painless/atomic_test.go:148-156 (optional): in the panic half of `TestAtomicReportsAFailedRollback`, nothing checks that Atomic actually called `Rollback`. It only checks that the panic still goes on.
  - `TestAtomicRollsBackOnPanic` already covers rolling back on a panic against the real database, so this is not a gap in AC8.
  - If you want the fake test to stand alone: give `failingRollbackTx` a pointer to a `rolledBack bool`, set it in `Rollback`, and assert it is true after the recover.

## Done well
- The new test fits the code well. `failingRollbackDB` and `failingRollbackTx` embed the `DB` and `pgx.Tx` interfaces as nil and override only `Begin` and `Rollback`. Any other call panics, so the test also proves Atomic calls nothing else on the failure path, and the comment at atomic_test.go:126-128 says so. The test asserts both `errors.Is(err, errBoom)` and `errors.Is(err, errRollback)`, and checks that a panic with a failing rollback still comes out as `"boom"`. That is exactly what the seventh review asked for, and it needs no database.
- Atomic (/mnt/nvme0n1p2/oss/go-painless/atomic.go:15-37) is still small and correct:
  - One deferred rollback guarded by `committed` handles both an error and a panic, with no `recover`.
  - The rollback uses `context.WithoutCancel`, so a cancelled ctx can't leave the transaction open.
  - fn's own error comes back unchanged when the rollback succeeds, and `TestAtomicCommitsAndRollsBack` checks that with `err != errBoom`.
- tasks.md now matches reality: the test counts and the "rerun after the last code change" claim agree with today's run.

Verdict: Ready
