-- name: ListActiveRefs :many
SELECT key, ref_count
FROM luggage_active_refs
WHERE ref_count > 0;

-- name: GetActiveRefCount :one
SELECT ref_count
FROM luggage_active_refs
WHERE key = $1;

-- name: IncrementActiveRef :exec
INSERT INTO luggage_active_refs (key, ref_count)
VALUES ($1, 1)
ON CONFLICT (key) DO UPDATE
SET ref_count = luggage_active_refs.ref_count + 1;

-- name: DecrementActiveRef :one
UPDATE luggage_active_refs
SET ref_count = ref_count - 1
WHERE key = $1
RETURNING ref_count;

-- name: DeleteActiveRef :exec
DELETE FROM luggage_active_refs
WHERE key = $1;
