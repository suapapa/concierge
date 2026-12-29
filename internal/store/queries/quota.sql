-- name: LockUserDailyQuota :one
SELECT quota_daily_max_uploads
FROM users
WHERE id = $1
FOR UPDATE;

-- name: LockUserDailyUploadCount :one
SELECT upload_count
FROM user_daily_uploads
WHERE user_id = $1
  AND upload_date = (timezone('UTC', now()))::date
FOR UPDATE;

-- name: IncrementUserDailyUpload :exec
INSERT INTO user_daily_uploads (user_id, upload_date, upload_count)
VALUES ($1, (timezone('UTC', now()))::date, 1)
ON CONFLICT (user_id, upload_date) DO UPDATE
SET upload_count = user_daily_uploads.upload_count + 1;

-- name: DecrementUserDailyUpload :exec
UPDATE user_daily_uploads
SET upload_count = GREATEST(0, upload_count - 1)
WHERE user_id = $1
  AND upload_date = (timezone('UTC', now()))::date;
