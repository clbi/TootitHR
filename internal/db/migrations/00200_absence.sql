-- +goose Up

-- Absence and leave (track 2, docs/plan.md): vacation, sick leave, care of
-- a sick child (VAB), parental leave and other leave. The kinds and their
-- rules (which need approval, which use the vacation balance) are defined
-- in internal/absence.

CREATE TABLE absences (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    person_id     uuid NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    kind          text NOT NULL
        CHECK (kind IN ('vacation', 'sick', 'vab', 'parental', 'leave', 'other')),
    start_date    date NOT NULL,
    -- NULL while a sick leave or VAB is ongoing: the person reports back
    -- when they return.
    end_date      date CHECK (end_date IS NULL OR end_date >= start_date),
    -- Share of a working day, in percent (50 for half days).
    extent        smallint NOT NULL DEFAULT 100 CHECK (extent BETWEEN 1 AND 100),
    -- pending and approved/rejected for kinds that need approval;
    -- reported for kinds that do not; cancelled by the person or HR.
    status        text NOT NULL
        CHECK (status IN ('pending', 'approved', 'rejected', 'reported', 'cancelled')),
    note          text NOT NULL DEFAULT '',
    decision_note text NOT NULL DEFAULT '',
    decided_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    decided_at    timestamptz,
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CHECK (end_date IS NOT NULL OR kind IN ('sick', 'vab'))
);
CREATE INDEX absences_person_idx ON absences (person_id, start_date);
CREATE INDEX absences_dates_idx ON absences (start_date, end_date);
CREATE INDEX absences_pending_idx ON absences (person_id) WHERE status = 'pending';

-- Vacation days per person and vacation year (the calendar year). A person
-- without a row has the default entitlement and nothing carried over.
CREATE TABLE vacation_balances (
    person_id     uuid NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    year          integer NOT NULL CHECK (year BETWEEN 2000 AND 2100),
    entitled_days integer NOT NULL CHECK (entitled_days BETWEEN 0 AND 100),
    carried_days  integer NOT NULL DEFAULT 0 CHECK (carried_days BETWEEN 0 AND 200),
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (person_id, year)
);

-- +goose Down
DROP TABLE vacation_balances;
DROP TABLE absences;
