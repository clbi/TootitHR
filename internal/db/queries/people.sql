-- The core of the person register (internal/people).

-- name: GetPerson :one
SELECT * FROM people WHERE id = $1;

-- name: PersonForUser :one
-- The person a user is: linked by user_id, or else by email.
SELECT * FROM people
WHERE user_id = @user_id OR (user_id IS NULL AND lower(email) = lower(@email::text))
ORDER BY user_id IS NULL
LIMIT 1;

-- name: LinkPersonToUser :exec
UPDATE people SET user_id = @user_id, updated_at = now() WHERE id = @id AND user_id IS NULL;

-- name: IsManagerOf :one
-- Whether manager is above person in the reporting line, at any depth.
WITH RECURSIVE chain (boss, depth) AS (
    SELECT p.manager_id, 1 FROM people p WHERE p.id = @person_id
    UNION ALL
    SELECT p.manager_id, c.depth + 1 FROM people p JOIN chain c ON p.id = c.boss
    WHERE c.depth < 50
)
SELECT EXISTS (SELECT 1 FROM chain WHERE chain.boss = @manager_id::uuid);

-- name: InsertPerson :one
INSERT INTO people (email, first_name, last_name, title, employment_type, org_unit_id, manager_id, start_date, end_date)
VALUES (@email, @first_name, @last_name, @title, @employment_type, @org_unit_id, @manager_id, @start_date, @end_date)
RETURNING *;
