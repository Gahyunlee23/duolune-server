-- name: CreateEntry :one
INSERT INTO entries (circle_id, author_id, source_language, template)
VALUES (sqlc.narg(circle_id), @author_id, @source_language, @template)
RETURNING *;

-- name: GetVisibleEntry :one
-- Private: author only. In a circle: members only, drafts for the author, blocked pairs hidden both ways.
SELECT e.* FROM entries e
WHERE e.id = @id AND e.deleted_at IS NULL
  AND (e.author_id = @viewer_id OR e.shared_at IS NOT NULL)
  AND (e.circle_id IS NULL OR EXISTS (
      SELECT 1 FROM circle_members m JOIN circles c ON c.id = m.circle_id
      WHERE m.circle_id = e.circle_id AND m.user_id = @viewer_id AND c.deleted_at IS NULL))
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE (b.blocker_id = @viewer_id AND b.blocked_id = e.author_id)
         OR (b.blocker_id = e.author_id AND b.blocked_id = @viewer_id));

-- name: GetOwnEntryForUpdate :one
SELECT e.* FROM entries e
WHERE e.id = @id AND e.author_id = @author_id AND e.deleted_at IS NULL
  AND (e.circle_id IS NULL OR EXISTS (
      SELECT 1 FROM circle_members m JOIN circles c ON c.id = m.circle_id
      WHERE m.circle_id = e.circle_id AND m.user_id = e.author_id AND c.deleted_at IS NULL))
FOR UPDATE OF e;

-- name: SaveEntry :one
UPDATE entries SET
    title = sqlc.narg(title),
    source_language = @source_language,
    template = @template,
    version = version + 1,
    edited_at = CASE WHEN status = 'published' AND (circle_id IS NULL OR shared_at IS NOT NULL) AND @changed::boolean THEN now() ELSE edited_at END
WHERE id = @id
RETURNING *;

-- name: PublishEntry :one
UPDATE entries SET status = 'published', published_at = now(),
    shared_at = CASE WHEN circle_id IS NOT NULL THEN now() END,
    version = version + 1
WHERE id = @id
RETURNING *;

-- name: ShareEntry :one
-- edited_at is cleared: readers never saw the earlier text.
UPDATE entries SET circle_id = @circle_id::uuid,
    shared_at = CASE WHEN status = 'published' THEN now() END,
    edited_at = NULL,
    version = version + 1
WHERE id = @id
RETURNING *;

-- name: SoftDeleteEntry :exec
UPDATE entries SET deleted_at = now() WHERE id = @id;

-- name: ListFeed :many
SELECT e.* FROM entries e
WHERE e.circle_id = @circle_id::uuid AND e.shared_at IS NOT NULL AND e.deleted_at IS NULL
  AND (sqlc.narg(before_at)::timestamptz IS NULL
       OR (e.shared_at, e.id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE (b.blocker_id = @viewer_id AND b.blocked_id = e.author_id)
         OR (b.blocker_id = e.author_id AND b.blocked_id = @viewer_id))
ORDER BY e.shared_at DESC, e.id DESC
LIMIT @page_size;

-- name: ListPrivate :many
SELECT * FROM entries
WHERE author_id = @author_id AND circle_id IS NULL AND status = 'published' AND deleted_at IS NULL
  AND (sqlc.narg(before_at)::timestamptz IS NULL
       OR (published_at, id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY published_at DESC, id DESC
LIMIT @page_size;

-- name: ListDrafts :many
SELECT e.* FROM entries e
WHERE e.author_id = @author_id AND e.status = 'draft' AND e.deleted_at IS NULL
  AND (e.circle_id IS NULL OR EXISTS (
      SELECT 1 FROM circle_members m JOIN circles c ON c.id = m.circle_id
      WHERE m.circle_id = e.circle_id AND m.user_id = e.author_id AND c.deleted_at IS NULL))
  AND (sqlc.narg(before_at)::timestamptz IS NULL
       OR (e.updated_at, e.id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY e.updated_at DESC, e.id DESC
LIMIT @page_size;
