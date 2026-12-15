-- Absence and leave (internal/absence).

-- name: InsertAbsence :one
INSERT INTO absences (person_id, kind, start_date, end_date, extent, status, note, created_by)
VALUES (@person_id, @kind, @start_date, @end_date, @extent, @status, @note, @created_by)
RETURNING *;

-- name: GetAbsence :one
SELECT * FROM absences WHERE id = $1;

-- name: GetAbsenceForUpdate :one
SELECT * FROM absences WHERE id = $1 FOR UPDATE;

-- name: OverlappingAbsences :many
-- Active absences of a person that share a day with [start, end]. An
-- ongoing absence (NULL end) counts up to today, so later absences can
-- still be planned.
SELECT * FROM absences
WHERE person_id = @person_id
  AND status IN ('pending', 'approved', 'reported')
  AND start_date <= @end_date::date
  AND coalesce(end_date, greatest(start_date, @today::date)) >= @start_date::date
  AND id <> @exclude_id::uuid
ORDER BY start_date;

-- name: DecideAbsence :one
UPDATE absences
SET status = @status, decision_note = @decision_note, decided_by = @decided_by, decided_at = now(), updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SetAbsenceStatus :one
UPDATE absences SET status = @status, updated_at = now() WHERE id = @id
RETURNING *;

-- name: SetAbsenceEnd :one
UPDATE absences SET end_date = @end_date, updated_at = now() WHERE id = @id
RETURNING *;

-- name: ListAbsences :many
-- Absences that share a day with [from, to], of the given persons or, when
-- all_people is true, of everyone. statuses filters when not empty.
SELECT a.*, p.first_name, p.last_name, p.email
FROM absences a
JOIN people p ON p.id = a.person_id
WHERE (@all_people::boolean OR a.person_id = ANY (@person_ids::uuid[]))
  AND a.start_date <= @to_date::date
  AND (a.end_date IS NULL OR a.end_date >= @from_date::date)
  AND (cardinality(@statuses::text[]) = 0 OR a.status = ANY (@statuses::text[]))
ORDER BY a.start_date, p.last_name, p.first_name
LIMIT 2000;

-- name: PendingAbsences :many
-- Requests waiting for a decision, of the given persons or of everyone.
SELECT a.*, p.first_name, p.last_name, p.email
FROM absences a
JOIN people p ON p.id = a.person_id
WHERE a.status = 'pending'
  AND (@all_people::boolean OR a.person_id = ANY (@person_ids::uuid[]))
ORDER BY a.start_date
LIMIT 500;

-- name: ReportsOf :many
-- Everyone below a manager in the reporting line, at any depth.
WITH RECURSIVE below (id, depth) AS (
    SELECT p.id, 1 FROM people p WHERE p.manager_id = @manager_id
    UNION
    SELECT p.id, b.depth + 1 FROM people p JOIN below b ON p.manager_id = b.id
    WHERE b.depth < 50
)
SELECT DISTINCT id FROM below;

-- name: VacationInYear :many
-- Vacation of a person that touches a year and counts against the balance.
SELECT * FROM absences
WHERE person_id = @person_id
  AND kind = 'vacation'
  AND status IN ('pending', 'approved')
  AND start_date <= make_date(@year::int, 12, 31)
  AND end_date >= make_date(@year::int, 1, 1)
ORDER BY start_date;

-- name: GetVacationBalance :one
SELECT * FROM vacation_balances WHERE person_id = @person_id AND year = @year;

-- name: UpsertVacationBalance :one
INSERT INTO vacation_balances (person_id, year, entitled_days, carried_days, updated_by)
VALUES (@person_id, @year, @entitled_days, @carried_days, @updated_by)
ON CONFLICT (person_id, year) DO UPDATE
SET entitled_days = EXCLUDED.entitled_days, carried_days = EXCLUDED.carried_days,
    updated_by = EXCLUDED.updated_by, updated_at = now()
RETURNING *;

-- name: ManagerOf :one
-- A person's manager, for notifications.
SELECT m.* FROM people p JOIN people m ON m.id = p.manager_id WHERE p.id = @person_id;
