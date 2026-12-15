-- name: UpsertAppleUser :one
-- Profile fields are written on first sign-in only.
INSERT INTO users (apple_sub, email, display_name, preferred_language)
VALUES (@apple_sub::text, sqlc.narg(email), @display_name, @preferred_language)
ON CONFLICT (apple_sub) DO UPDATE SET apple_sub = EXCLUDED.apple_sub
RETURNING *;

-- name: GetActiveUser :one
SELECT * FROM users WHERE id = @id AND deleted_at IS NULL;

-- name: InsertRefreshToken :exec
INSERT INTO refresh_tokens (user_id, family_id, token_hash, expires_at)
VALUES (@user_id, @family_id, @token_hash, @expires_at);

-- name: GetRefreshTokenForUpdate :one
SELECT * FROM refresh_tokens WHERE token_hash = @token_hash FOR UPDATE;

-- name: RevokeRefreshToken :exec
UPDATE refresh_tokens SET revoked_at = now() WHERE id = @id AND revoked_at IS NULL;

-- name: RevokeRefreshFamily :exec
UPDATE refresh_tokens SET revoked_at = now() WHERE family_id = @family_id AND revoked_at IS NULL;
