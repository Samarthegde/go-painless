# 11. Hooks and actions raise errors, which the router recovers

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D8
- **Replaces:** Nothing

## Context

DRF code stops a request by raising: `raise ValidationError(...)`, `self.get_object()` raising
its 404. Go's convention is returned errors. A first version gave every hook an error result;
the user found the `if err != nil` after each call the main thing that made the code read like
Go rather than DRF.

## Decision

Hooks and actions have no error results. `rest.Raise(err)` panics with a value the router
recovers and answers: `ValidationError` and `FieldError` with 400, `NotFound` with 404,
`APIError` with its status, and any other error, or any other panic, with a logged, generic
500. `GetObject` raises its own 404. `rest.Check`, `rest.Must`, `rest.Save` and `rest.Delete`
raise the errors of ORM calls. Writes run in `painless.Atomic`, so a raise rolls them back.

## Consequences

- **We gain:** Hooks that read like DRF methods, without error plumbing.
- **We give up:** Go's convention that errors are values, which Go reviewers will find unusual.
  A raise in a goroutine the hook starts isn't recovered, and crashes the program. A hook's
  signature doesn't show which calls may stop it.
- **Revisit when:** Hooks routinely start goroutines, or call code that recovers panics itself.

## Alternatives

- **Returned errors:** built first; explicit but noisy.
- **Both styles:** two signatures for every hook to check and document.
