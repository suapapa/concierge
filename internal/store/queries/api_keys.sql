-- name: CreateAPIKey :one
INSERT INTO api_keys (user_id, token_hash, prefix, label)
VALUES ($1, $2, $3, $4)
RETURNING
    id,
    prefix,
    COALESCE(label, '')::text AS label,
    created_at,
    last_used_at;

-- name: ListAPIKeys :many
SELECT
    id,
    prefix,
    COALESCE(label, '')::text AS label,
    created_at,
    last_used_at
FROM api_keys
WHERE user_id = $1
ORDER BY id DESC;

-- name: DeleteAPIKey :execrows
DELETE FROM api_keys
WHERE id = $1 AND user_id = $2;

-- name: LookupAPIKey :one
UPDATE api_keys k
SET last_used_at = now()
FROM users u
WHERE k.token_hash = $1
  AND u.id = k.user_id
  AND u.disabled = FALSE
RETURNING u.id AS user_id, u.role;
