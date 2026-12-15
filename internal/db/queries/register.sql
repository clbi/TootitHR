-- The person register's API (internal/people).

-- name: ListPeople :many
-- Everyone in the register, with the names of their unit and manager.
SELECT p.*,
    coalesce(u.name, '')::text AS org_unit_name,
    coalesce(nullif(trim(m.first_name || ' ' || m.last_name), ''), m.email, '')::text AS manager_name
FROM people p
LEFT JOIN org_units u ON u.id = p.org_unit_id
LEFT JOIN people m ON m.id = p.manager_id
ORDER BY lower(p.first_name), lower(p.last_name), lower(p.email);

-- name: GetPersonDetails :one
SELECT p.*,
    coalesce(u.name, '')::text AS org_unit_name,
    coalesce(nullif(trim(m.first_name || ' ' || m.last_name), ''), m.email, '')::text AS manager_name
FROM people p
LEFT JOIN org_units u ON u.id = p.org_unit_id
LEFT JOIN people m ON m.id = p.manager_id
WHERE p.id = @id;

-- name: GetPersonByEmail :one
SELECT * FROM people WHERE lower(email) = lower(@email::text);

-- name: CreatePerson :one
INSERT INTO people (
    email, first_name, last_name, title, employment_type, org_unit_id, manager_id, start_date, end_date,
    work_phone, location, employee_number, company, emergency_contact,
    personal_number, birth_date, private_email, private_phone, street_address, postal_code, city, bank_account, hr_notes
) VALUES (
    @email, @first_name, @last_name, @title, @employment_type, @org_unit_id, @manager_id, @start_date, @end_date,
    @work_phone, @location, @employee_number, @company, @emergency_contact,
    @personal_number, @birth_date, @private_email, @private_phone, @street_address, @postal_code, @city, @bank_account, @hr_notes
)
RETURNING id;

-- name: UpdatePerson :exec
UPDATE people SET
    email = @email, first_name = @first_name, last_name = @last_name, title = @title,
    employment_type = @employment_type, org_unit_id = @org_unit_id, manager_id = @manager_id,
    start_date = @start_date, end_date = @end_date,
    work_phone = @work_phone, location = @location, employee_number = @employee_number, company = @company,
    emergency_contact = @emergency_contact, personal_number = @personal_number, birth_date = @birth_date,
    private_email = @private_email, private_phone = @private_phone, street_address = @street_address,
    postal_code = @postal_code, city = @city, bank_account = @bank_account, hr_notes = @hr_notes,
    updated_at = now()
WHERE id = @id;

-- name: ManagerCycle :one
-- Whether making manager the manager of person would close a loop: person
-- is manager, or above manager in the reporting line.
WITH RECURSIVE chain (id, depth) AS (
    SELECT @manager_id::uuid, 0
    UNION ALL
    SELECT p.manager_id, c.depth + 1 FROM people p JOIN chain c ON p.id = c.id
    WHERE p.manager_id IS NOT NULL AND c.depth < 100
)
SELECT EXISTS (SELECT 1 FROM chain WHERE chain.id = @person_id::uuid);

-- name: ListOrgUnits :many
-- Every unit, with its head's name and how many current people it has.
SELECT o.*,
    coalesce(nullif(trim(h.first_name || ' ' || h.last_name), ''), h.email, '')::text AS head_name,
    (SELECT count(*) FROM people p WHERE p.org_unit_id = o.id AND (p.end_date IS NULL OR p.end_date >= current_date))::int AS people_count
FROM org_units o
LEFT JOIN people h ON h.id = o.head_id
ORDER BY lower(o.name);

-- name: GetOrgUnit :one
SELECT * FROM org_units WHERE id = @id;

-- name: CreateOrgUnit :one
INSERT INTO org_units (name, parent_id, head_id) VALUES (@name, @parent_id, @head_id)
RETURNING *;

-- name: UpdateOrgUnit :one
UPDATE org_units SET name = @name, parent_id = @parent_id, head_id = @head_id, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: DeleteOrgUnit :execrows
DELETE FROM org_units WHERE id = @id;

-- name: OrgUnitInUse :one
-- Whether the unit has sub-units or people, so it cannot be deleted.
SELECT (EXISTS (SELECT 1 FROM org_units WHERE parent_id = @id::uuid)
    OR EXISTS (SELECT 1 FROM people WHERE org_unit_id = @id::uuid))::boolean AS in_use;

-- name: OrgUnitCycle :one
-- Whether making parent the parent of unit would close a loop.
WITH RECURSIVE chain (id, depth) AS (
    SELECT @parent_id::uuid, 0
    UNION ALL
    SELECT o.parent_id, c.depth + 1 FROM org_units o JOIN chain c ON o.id = c.id
    WHERE o.parent_id IS NOT NULL AND c.depth < 100
)
SELECT EXISTS (SELECT 1 FROM chain WHERE chain.id = @unit_id::uuid);

-- name: FindOrgUnitsByName :many
SELECT * FROM org_units WHERE lower(name) = lower(@name::text) ORDER BY created_at;
