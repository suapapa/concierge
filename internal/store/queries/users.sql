-- name: GetUserByOIDC :one
SELECT
    id,
    oidc_issuer,
    oidc_subject,
    email,
    COALESCE(display_name, '')::text AS display_name,
    COALESCE(picture_url, '')::text AS picture_url,
    role,
    disabled,
    quota_max_pool_bytes,
    quota_max_single_file_bytes,
    quota_daily_max_uploads
FROM users
WHERE oidc_issuer = $1 AND oidc_subject = $2;

-- name: GetUserByID :one
SELECT
    id,
    oidc_issuer,
    oidc_subject,
    email,
    COALESCE(display_name, '')::text AS display_name,
    COALESCE(picture_url, '')::text AS picture_url,
    role,
    disabled,
    quota_max_pool_bytes,
    quota_max_single_file_bytes,
    quota_daily_max_uploads
FROM users
WHERE id = $1;

-- name: ListUsers :many
SELECT
    id,
    oidc_issuer,
    oidc_subject,
    email,
    COALESCE(display_name, '')::text AS display_name,
    COALESCE(picture_url, '')::text AS picture_url,
    role,
    disabled,
    quota_max_pool_bytes,
    quota_max_single_file_bytes,
    quota_daily_max_uploads
FROM users
ORDER BY id;

-- name: InsertOIDCUser :one
INSERT INTO users (oidc_issuer, oidc_subject, email, display_name, picture_url, role, last_login_at)
VALUES ($1, $2, $3, $4, $5, $6, now())
RETURNING
    id,
    oidc_issuer,
    oidc_subject,
    email,
    COALESCE(display_name, '')::text AS display_name,
    COALESCE(picture_url, '')::text AS picture_url,
    role,
    disabled,
    quota_max_pool_bytes,
    quota_max_single_file_bytes,
    quota_daily_max_uploads;

-- name: UpdateUserProfileOnLogin :exec
UPDATE users
SET email = $3,
    display_name = $4,
    picture_url = $5,
    last_login_at = now(),
    updated_at = now()
WHERE oidc_issuer = $1 AND oidc_subject = $2;

-- name: SetUserRole :execrows
UPDATE users
SET role = $2,
    updated_at = now()
WHERE id = $1;

-- name: SetUserDisabled :execrows
UPDATE users
SET disabled = $2,
    updated_at = now()
WHERE id = $1;

-- name: CountActiveAdmins :one
SELECT count(*)::bigint
FROM users
WHERE role = 'admin' AND disabled = FALSE;

-- name: UpdateUserQuotas :execrows
UPDATE users
SET quota_max_pool_bytes = $2,
    quota_max_single_file_bytes = $3,
    quota_daily_max_uploads = $4,
    updated_at = now()
WHERE id = $1;
