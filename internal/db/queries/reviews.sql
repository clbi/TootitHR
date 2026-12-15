-- Reviews and goals (internal/reviews).

-- name: ListReviews :many
-- Reviews the viewer may see: all for HR (see_all), else their own and
-- those of their reports.
SELECT r.id, r.person_id, r.holder_id, r.kind, r.status, r.scheduled_at, r.created_at, r.updated_at,
       trim(p.first_name || ' ' || p.last_name)::text AS person_name,
       coalesce(trim(h.first_name || ' ' || h.last_name), '')::text AS holder_name,
       (SELECT count(*) FROM goals g WHERE g.review_id = r.id)::int AS goal_count
FROM reviews r
JOIN people p ON p.id = r.person_id
LEFT JOIN people h ON h.id = r.holder_id
WHERE (sqlc.narg(person_id)::uuid IS NULL OR r.person_id = sqlc.narg(person_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR r.status = sqlc.narg(status)::text)
  AND (@see_all::bool OR r.person_id = @me::uuid OR r.person_id = ANY (@reports::uuid[]))
ORDER BY r.scheduled_at DESC NULLS FIRST, r.created_at DESC
LIMIT 500;

-- name: GetReview :one
SELECT r.*,
       trim(p.first_name || ' ' || p.last_name)::text AS person_name,
       coalesce(trim(h.first_name || ' ' || h.last_name), '')::text AS holder_name
FROM reviews r
JOIN people p ON p.id = r.person_id
LEFT JOIN people h ON h.id = r.holder_id
WHERE r.id = $1;

-- name: InsertReview :one
INSERT INTO reviews (person_id, holder_id, kind, scheduled_at, created_by)
VALUES (@person_id, @holder_id, @kind, @scheduled_at, @created_by)
RETURNING id;

-- name: UpdateReview :exec
UPDATE reviews SET holder_id = @holder_id, kind = @kind, status = @status, scheduled_at = @scheduled_at,
    preparation = @preparation, notes = @notes, manager_notes = @manager_notes, updated_at = now()
WHERE id = @id;

-- name: DeleteReview :exec
DELETE FROM reviews WHERE id = $1;

-- name: ListGoals :many
SELECT * FROM goals WHERE person_id = $1
ORDER BY status = 'open' DESC, due_date NULLS LAST, created_at;

-- name: GetGoal :one
SELECT * FROM goals WHERE id = $1;

-- name: InsertGoal :one
INSERT INTO goals (person_id, review_id, title, description, due_date, created_by)
VALUES (@person_id, @review_id, @title, @description, @due_date, @created_by)
RETURNING *;

-- name: UpdateGoal :one
UPDATE goals SET title = @title, description = @description, due_date = @due_date, status = @status,
    progress = @progress, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: DeleteGoal :exec
DELETE FROM goals WHERE id = $1;
