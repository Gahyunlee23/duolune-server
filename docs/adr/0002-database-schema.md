# ADR 0002: Database schema for Phase 1-3

- Status: Accepted
- Date: 2026-12-14

## Context

The schema must support a two-person shared journal now and circles of 3+ later,
with per-paragraph translation, comments and reactions. PostgreSQL 18+.
Nothing has been shared or deployed yet, so the revision was folded into
`0001_init.sql` instead of being added as a second migration.

## Decisions

1. **Circles from day one.** Membership is a join table; 3+ members needs no schema change.
2. **Paragraphs are the unit** of translation, comment and reaction. IDs survive edits.
   Removed paragraphs are soft-deleted and lose their `position`.
3. **Translations are content-addressed** by
   `(content_hash, source_language, target_language, tone, prompt_version)`.
   Editing text changes the hash, so there is no manual invalidation.
4. **Jobs live in Postgres** (`FOR UPDATE SKIP LOCKED`) and are inserted in the same
   transaction as the state change (outbox). No separate broker.
5. **Highlight offsets are Unicode code points**, half-open `[start, end)`, stored with
   the paragraph hash they refer to so stale highlights are detectable.
6. **Users are anonymized, never hard-deleted.**
7. **Refresh tokens are stored as SHA-256** and grouped into rotation families.
8. **Block and report tables** exist for App Store Review Guideline 1.2.
9. **Enum-like values are `text` + named `CHECK`**, not Postgres enum types.

## Consequences

- From the first shared or deployed database on, `0001_init.sql` is frozen;
  changes go into new migrations.
- Orphaned translation cache rows accumulate and will need periodic cleanup.
- Membership and block filtering are enforced by the application, not the database.
