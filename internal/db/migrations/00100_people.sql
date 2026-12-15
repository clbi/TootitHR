-- +goose Up

-- The core of the person register (track 1, docs/plan.md). Other modules
-- refer to people(id) and use internal/people for access checks; they do
-- not add person tables of their own.

-- Departments and teams, as a tree.
CREATE TABLE org_units (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL CHECK (name <> ''),
    parent_id  uuid REFERENCES org_units (id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX org_units_parent_idx ON org_units (parent_id);

-- Everyone who works for the company: employees and consultants. A person
-- is linked to the user account that signs in by user_id, or until then by
-- email.
CREATE TABLE people (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid UNIQUE REFERENCES users (id) ON DELETE SET NULL,
    email           text NOT NULL CHECK (email <> ''),
    first_name      text NOT NULL DEFAULT '',
    last_name       text NOT NULL DEFAULT '',
    title           text NOT NULL DEFAULT '',
    employment_type text NOT NULL DEFAULT 'permanent'
        CHECK (employment_type IN ('permanent', 'fixed_term', 'probation', 'hourly', 'consultant')),
    org_unit_id     uuid REFERENCES org_units (id) ON DELETE SET NULL,
    manager_id      uuid REFERENCES people (id) ON DELETE SET NULL CHECK (manager_id <> id),
    start_date      date,
    end_date        date CHECK (end_date IS NULL OR start_date IS NULL OR end_date >= start_date),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX people_email_key ON people (lower(email));
CREATE INDEX people_manager_idx ON people (manager_id);
CREATE INDEX people_org_unit_idx ON people (org_unit_id);

-- +goose Down
DROP TABLE people;
DROP TABLE org_units;
