-- name: CreateSession :exec
INSERT INTO sessions (
    user_id,
    token_hash,
    expires_at,
    absolute_expires_at,
    last_used_at,
    user_agent,
    ip_address,
    id_token
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: LookupSession :one
SELECT
    s.id AS session_id,
    u.id AS user_id,
    u.role,
    s.expires_at,
    s.absolute_expires_at,
    s.last_used_at
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1
  AND s.expires_at > now()
  AND s.absolute_expires_at > now()
  AND u.disabled = FALSE;

-- name: TouchSession :exec
UPDATE sessions
SET last_used_at = now(),
    expires_at = LEAST(sqlc.arg(new_expires_at)::timestamptz, absolute_expires_at)
WHERE id = $1;

-- name: DeleteSessionReturningIDToken :one
DELETE FROM sessions
WHERE token_hash = $1
RETURNING COALESCE(id_token, '')::text AS id_token;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions
WHERE expires_at <= now() OR absolute_expires_at <= now();

-- name: ListUserSessions :many
SELECT
    id,
    created_at,
    last_used_at,
    expires_at,
    absolute_expires_at,
    COALESCE(user_agent, '')::text AS user_agent,
    COALESCE(ip_address, '')::text AS ip_address
FROM sessions
WHERE user_id = $1
  AND expires_at > now()
  AND absolute_expires_at > now()
ORDER BY last_used_at DESC, id DESC;

-- name: DeleteUserSessionByID :execrows
DELETE FROM sessions
WHERE id = $1 AND user_id = $2;

-- name: DeleteOtherUserSessions :execrows
DELETE FROM sessions
WHERE user_id = $1 AND id <> $2;

-- name: DeleteAllUserSessions :execrows
DELETE FROM sessions
WHERE user_id = $1;
