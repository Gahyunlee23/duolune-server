# ADR 0003: Private entries and one-way sharing

- Status: Accepted
- Date: 2026-12-14

## Decisions

1. `status` (draft/published) means "is it still being written". `circle_id` NULL or set
   means "who can read it". The two are independent, so unfinished drafts and private
   diary entries are not mixed up.
2. Sharing is one-way. A private entry can be shared; a shared one cannot become private
   or move to another circle. Reversing it would require deciding what happens to other
   members' comments and reactions.
3. Private entries have no translation, comments or reactions. The translation job is
   enqueued when an entry becomes readable by a circle, so LLM cost is spent only on
   text that will be read.

## Implementation

- `shared_at` records when the circle could first read the entry and orders the feed, so
  an old private entry appears as new when shared. `edited_at` only covers later edits.
- Triggers enforce one-way sharing and block comments and reactions on unshared entries.
- A draft created for a circle already has `circle_id`, so it cannot be made private.
- `0001_init.sql` was edited in place: no shared or deployed database existed yet.
