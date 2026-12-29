-- +goose Up
-- Generic OIDC identities, user disable flag, and session lifecycle/metadata fields.

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS oidc_issuer TEXT,
    ADD COLUMN IF NOT EXISTS oidc_subject TEXT,
    ADD COLUMN IF NOT EXISTS disabled BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE users
SET oidc_issuer = 'https://accounts.google.com',
    oidc_subject = google_sub
WHERE oidc_issuer IS NULL AND google_sub IS NOT NULL;

ALTER TABLE users
    ALTER COLUMN google_sub DROP NOT NULL,
    ALTER COLUMN oidc_issuer SET NOT NULL,
    ALTER COLUMN oidc_subject SET NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS users_oidc_issuer_subject_uidx
    ON users (oidc_issuer, oidc_subject);

ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS absolute_expires_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ADD COLUMN IF NOT EXISTS user_agent TEXT,
    ADD COLUMN IF NOT EXISTS ip_address TEXT,
    ADD COLUMN IF NOT EXISTS id_token TEXT;

UPDATE sessions
SET absolute_expires_at = expires_at
WHERE absolute_expires_at IS NULL;

ALTER TABLE sessions
    ALTER COLUMN absolute_expires_at SET NOT NULL;

-- +goose Down
ALTER TABLE sessions
    DROP COLUMN IF EXISTS id_token,
    DROP COLUMN IF EXISTS ip_address,
    DROP COLUMN IF EXISTS user_agent,
    DROP COLUMN IF EXISTS last_used_at,
    DROP COLUMN IF EXISTS absolute_expires_at;

DROP INDEX IF EXISTS users_oidc_issuer_subject_uidx;

ALTER TABLE users
    DROP COLUMN IF EXISTS disabled,
    DROP COLUMN IF EXISTS oidc_subject,
    DROP COLUMN IF EXISTS oidc_issuer;
