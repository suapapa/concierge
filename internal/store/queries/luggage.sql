-- name: InsertLuggage :exec
INSERT INTO luggage_objects (key, owner_user_id, filename, mime_type, file_size_bytes, expires_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: UpsertLuggage :exec
INSERT INTO luggage_objects (key, owner_user_id, filename, mime_type, file_size_bytes, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (key) DO UPDATE SET
    owner_user_id = EXCLUDED.owner_user_id,
    filename = EXCLUDED.filename,
    mime_type = EXCLUDED.mime_type,
    file_size_bytes = EXCLUDED.file_size_bytes,
    expires_at = EXCLUDED.expires_at;

-- name: DeleteLuggageByKey :exec
DELETE FROM luggage_objects
WHERE key = $1;

-- name: GetLuggageByKey :one
SELECT key, owner_user_id, filename, mime_type, file_size_bytes, expires_at, created_at
FROM luggage_objects
WHERE key = $1;

-- name: SumLuggageBytesByOwner :one
SELECT COALESCE(SUM(file_size_bytes), 0)::bigint AS total_bytes
FROM luggage_objects
WHERE owner_user_id = $1;

-- name: ListLuggageKeysExpiredBefore :many
SELECT key
FROM luggage_objects
WHERE expires_at < $1
ORDER BY expires_at ASC
LIMIT $2;

-- name: ListLuggage :many
SELECT key, owner_user_id, filename, mime_type, file_size_bytes, expires_at, created_at
FROM luggage_objects
ORDER BY key;

-- name: ListLuggageByOwner :many
SELECT key, owner_user_id, filename, mime_type, file_size_bytes, expires_at, created_at
FROM luggage_objects
WHERE owner_user_id = $1
ORDER BY key;
