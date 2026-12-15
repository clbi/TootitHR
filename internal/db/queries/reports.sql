-- Reports and exports (internal/reports). Reports read other modules'
-- tables; they never write HR data.

-- name: ReportPeople :many
-- Everyone in the register with the names of their unit and manager.
SELECT p.id, p.email, p.first_name, p.last_name, p.title, p.employment_type,
       p.org_unit_id, coalesce(u.name, '')::text AS unit_name,
       p.manager_id, coalesce(trim(m.first_name || ' ' || m.last_name), '')::text AS manager_name,
       p.start_date, p.end_date
FROM people p
LEFT JOIN org_units u ON u.id = p.org_unit_id
LEFT JOIN people m ON m.id = p.manager_id
ORDER BY lower(p.last_name), lower(p.first_name), lower(p.email);

-- name: PeopleBelow :many
-- Everyone below manager in the reporting line, at any depth.
WITH RECURSIVE below (id, depth) AS (
    SELECT p.id, 1 FROM people p WHERE p.manager_id = @manager_id::uuid
    UNION
    SELECT p.id, b.depth + 1 FROM people p JOIN below b ON p.manager_id = b.id
    WHERE b.depth < 50
)
SELECT DISTINCT below.id::uuid FROM below;
