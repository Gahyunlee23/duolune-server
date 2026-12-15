-- name: ListLiveParagraphs :many
SELECT * FROM paragraphs WHERE entry_id = @entry_id AND deleted_at IS NULL ORDER BY position;

-- name: ListAllParagraphs :many
SELECT * FROM paragraphs WHERE entry_id = @entry_id;

-- name: InsertParagraph :execrows
-- 0 rows means the id already belongs to another entry.
INSERT INTO paragraphs (id, entry_id, position, body, content_hash)
VALUES (@id, @entry_id, @position::int, @body, @content_hash)
ON CONFLICT (id) DO NOTHING;

-- name: UpdateParagraph :exec
UPDATE paragraphs SET position = @position::int, body = @body, content_hash = @content_hash, deleted_at = NULL
WHERE id = @id AND entry_id = @entry_id;

-- name: SoftDeleteParagraph :exec
UPDATE paragraphs SET position = NULL, deleted_at = now() WHERE id = @id AND deleted_at IS NULL;
