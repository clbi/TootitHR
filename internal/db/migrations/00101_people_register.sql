-- +goose Up

-- The rest of the person register (track 1): work contact details,
-- employment details, private and sensitive details, and the head of each
-- organisation unit. Which fields a viewer sees is decided in
-- internal/people (view.go), from people.Access.

ALTER TABLE people
    -- Directory: everyone signed in sees these.
    ADD COLUMN work_phone        text NOT NULL DEFAULT '',
    ADD COLUMN location          text NOT NULL DEFAULT '',
    -- Employment: HR, the person and their managers see these.
    ADD COLUMN employee_number   text NOT NULL DEFAULT '',
    ADD COLUMN company           text NOT NULL DEFAULT '',
    ADD COLUMN emergency_contact text NOT NULL DEFAULT '',
    -- Sensitive: only HR and the person themselves see these.
    ADD COLUMN personal_number   text NOT NULL DEFAULT '',
    ADD COLUMN birth_date        date,
    ADD COLUMN private_email     text NOT NULL DEFAULT '',
    ADD COLUMN private_phone     text NOT NULL DEFAULT '',
    ADD COLUMN street_address    text NOT NULL DEFAULT '',
    ADD COLUMN postal_code       text NOT NULL DEFAULT '',
    ADD COLUMN city              text NOT NULL DEFAULT '',
    ADD COLUMN bank_account      text NOT NULL DEFAULT '',
    -- HR only.
    ADD COLUMN hr_notes          text NOT NULL DEFAULT '';

CREATE UNIQUE INDEX people_employee_number_key ON people (employee_number) WHERE employee_number <> '';

-- The person who leads the unit, shown in the organisation tree.
ALTER TABLE org_units
    ADD COLUMN head_id uuid REFERENCES people (id) ON DELETE SET NULL;
CREATE UNIQUE INDEX org_units_name_key ON org_units (coalesce(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), lower(name));

-- +goose Down
DROP INDEX org_units_name_key;
ALTER TABLE org_units DROP COLUMN head_id;
DROP INDEX people_employee_number_key;
ALTER TABLE people
    DROP COLUMN work_phone,
    DROP COLUMN location,
    DROP COLUMN employee_number,
    DROP COLUMN company,
    DROP COLUMN emergency_contact,
    DROP COLUMN personal_number,
    DROP COLUMN birth_date,
    DROP COLUMN private_email,
    DROP COLUMN private_phone,
    DROP COLUMN street_address,
    DROP COLUMN postal_code,
    DROP COLUMN city,
    DROP COLUMN bank_account,
    DROP COLUMN hr_notes;
