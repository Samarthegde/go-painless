# 9. Match DRF's responses exactly: status codes, bodies, messages and input conversion

- **Status:** Accepted
- **Date:** 2026-12-30
- **Spec:** [specs/drf-core/requirements.md](../../specs/drf-core/requirements.md), decision D5
- **Replaces:** Nothing

## Context

Teams moving from Django REST framework bring frontends and clients written against DRF's
responses: `{"title": ["This field is required."]}`, `{"detail": "Not found."}`, its
pagination envelope, its lenient parsing of `"5"` as an integer.

## Decision

Status codes, body shapes, messages and input conversion are DRF 3.18's, read from its source,
and django-filter's where its backend is concerned. The few deliberate differences (such as
floats printing as Go prints them) are listed in the README. Where the spec and DRF's source
disagreed during the build, the spec was corrected to DRF: the order of declared fields, and
django-filter's handling of booleans it doesn't recognise.

## Consequences

- **We gain:** A DRF client works unchanged, and DRF developers know what to expect.
- **We give up:** DRF's awkward parts come along: lists of messages per field, lenient
  pagination and ordering parameters, and `?in_stock=maybe` meaning no filter.
- **Revisit when:** DRF changes its messages, or users want their own error format; a custom
  exception handler setting can be added then.

## Alternatives

- **A cleaner format of our own:** DRF clients and habits wouldn't carry over.
