-- name: IsCircleMember :one
SELECT EXISTS (
    SELECT 1 FROM circle_members m JOIN circles c ON c.id = m.circle_id
    WHERE m.circle_id = @circle_id AND m.user_id = @user_id AND c.deleted_at IS NULL
);

-- name: CreateCircle :one
INSERT INTO circles (name, created_by) VALUES (sqlc.narg(name), @created_by) RETURNING *;

-- name: AddCircleMember :exec
INSERT INTO circle_members (circle_id, user_id, role) VALUES (@circle_id, @user_id, @role)
ON CONFLICT DO NOTHING;

-- name: GetCircle :one
SELECT * FROM circles WHERE id = @id AND deleted_at IS NULL;

-- name: ListMyCircles :many
SELECT c.* FROM circles c JOIN circle_members m ON m.circle_id = c.id
WHERE m.user_id = @user_id AND c.deleted_at IS NULL
ORDER BY m.joined_at DESC, c.id;

-- name: CreateInvite :exec
INSERT INTO invites (code, circle_id, created_by, expires_at)
VALUES (@code, @circle_id, @created_by, @expires_at);

-- name: GetInviteForUpdate :one
SELECT * FROM invites WHERE code = @code FOR UPDATE;

-- name: UseInvite :exec
UPDATE invites SET used_by = @used_by::uuid, used_at = now() WHERE code = @code;

-- name: IsBlockedPair :one
SELECT EXISTS (
    SELECT 1 FROM user_blocks
    WHERE (blocker_id = @a AND blocked_id = @b) OR (blocker_id = @b AND blocked_id = @a)
);
