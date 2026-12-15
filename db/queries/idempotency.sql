-- name: DeleteExpiredIdempotencyKey :exec
DELETE FROM idempotency_keys WHERE user_id = @user_id AND key = @key AND created_at < @cutoff;

-- name: ClaimIdempotencyKey :execrows
INSERT INTO idempotency_keys (user_id, key, request_hash) VALUES (@user_id, @key, @request_hash)
ON CONFLICT (user_id, key) DO NOTHING;

-- name: GetIdempotencyKey :one
SELECT * FROM idempotency_keys WHERE user_id = @user_id AND key = @key;

-- name: CompleteIdempotencyKey :exec
UPDATE idempotency_keys SET response_status = @response_status::int, response_body = @response_body
WHERE user_id = @user_id AND key = @key;

-- name: ReleaseIdempotencyKey :exec
DELETE FROM idempotency_keys WHERE user_id = @user_id AND key = @key;
