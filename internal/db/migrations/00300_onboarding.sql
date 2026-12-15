-- +goose Up

-- On- and offboarding (track 3, docs/plan.md). HR keeps templates of tasks;
-- a checklist is a template applied to one person, with real due dates
-- counted from the person's start date (onboarding) or end date
-- (offboarding).

-- Who does a task: HR staff, the person's manager, the person themselves,
-- or one named person (for example someone in IT).
-- Kept as text with a CHECK so a new role is a one-line migration.

CREATE TABLE onboarding_templates (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind        text NOT NULL CHECK (kind IN ('onboarding', 'offboarding')),
    name        text NOT NULL CHECK (name <> ''),
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE onboarding_template_tasks (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    template_id        uuid NOT NULL REFERENCES onboarding_templates (id) ON DELETE CASCADE,
    position           integer NOT NULL,
    title              text NOT NULL CHECK (title <> ''),
    description        text NOT NULL DEFAULT '',
    assignee_role      text NOT NULL CHECK (assignee_role IN ('hr', 'manager', 'person', 'other')),
    -- Set when assignee_role is 'other'.
    assignee_person_id uuid REFERENCES people (id) ON DELETE SET NULL,
    -- Days after (or, when negative, before) the start or end date.
    offset_days        integer NOT NULL DEFAULT 0 CHECK (offset_days BETWEEN -365 AND 365)
);
CREATE INDEX onboarding_template_tasks_template_idx ON onboarding_template_tasks (template_id, position);

CREATE TABLE checklists (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    person_id   uuid NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    template_id uuid REFERENCES onboarding_templates (id) ON DELETE SET NULL,
    kind        text NOT NULL CHECK (kind IN ('onboarding', 'offboarding')),
    name        text NOT NULL CHECK (name <> ''),
    -- The start date (onboarding) or end date (offboarding) the due dates
    -- were counted from.
    anchor_date date NOT NULL,
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX checklists_person_idx ON checklists (person_id);

CREATE TABLE checklist_tasks (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    checklist_id       uuid NOT NULL REFERENCES checklists (id) ON DELETE CASCADE,
    position           integer NOT NULL,
    title              text NOT NULL CHECK (title <> ''),
    description        text NOT NULL DEFAULT '',
    assignee_role      text NOT NULL CHECK (assignee_role IN ('hr', 'manager', 'person', 'other')),
    -- Who does the task. Resolved when the checklist is made: the manager,
    -- the person, or the named person. NULL for HR tasks (any HR staff) and
    -- when the person has no manager yet.
    assignee_person_id uuid REFERENCES people (id) ON DELETE SET NULL,
    due_date           date NOT NULL,
    done_at            timestamptz,
    done_by            uuid REFERENCES users (id) ON DELETE SET NULL,
    -- The last day a reminder about this task was emailed.
    reminded_on        date
);
CREATE INDEX checklist_tasks_checklist_idx ON checklist_tasks (checklist_id, position);
CREATE INDEX checklist_tasks_assignee_open_idx ON checklist_tasks (assignee_person_id, due_date) WHERE done_at IS NULL;
CREATE INDEX checklist_tasks_open_due_idx ON checklist_tasks (due_date) WHERE done_at IS NULL;

-- Two templates to start from; HR changes them in the app.
-- +goose StatementBegin
DO $$
DECLARE
    t uuid;
BEGIN
    INSERT INTO onboarding_templates (kind, name, description)
    VALUES ('onboarding', 'Ny medarbetare', 'Standard för nya anställda och konsulter.')
    RETURNING id INTO t;
    INSERT INTO onboarding_template_tasks (template_id, position, title, description, assignee_role, offset_days) VALUES
        (t, 1, 'Skicka anställningsavtal för underskrift', '', 'hr', -21),
        (t, 2, 'Beställ dator och telefon', 'Kontakta IT i god tid före första dagen.', 'manager', -14),
        (t, 3, 'Skapa konton (e-post, system, behörigheter)', '', 'hr', -5),
        (t, 4, 'Planera första veckan och utse en fadder', '', 'manager', -3),
        (t, 5, 'Välkomstsamtal och genomgång av arbetsuppgifter', '', 'manager', 0),
        (t, 6, 'Fyll i kontaktuppgifter, närmast anhörig och bankkonto', '', 'person', 0),
        (t, 7, 'Gå igenom personalhandbok, IT-policy och arbetsmiljö', '', 'person', 5),
        (t, 8, 'Uppföljningssamtal efter första månaden', '', 'manager', 30),
        (t, 9, 'Avstämning inför provanställningens slut', 'Gäller provanställda.', 'hr', 150);

    INSERT INTO onboarding_templates (kind, name, description)
    VALUES ('offboarding', 'Avslut av anställning eller uppdrag', 'Standard när någon slutar.')
    RETURNING id INTO t;
    INSERT INTO onboarding_template_tasks (template_id, position, title, description, assignee_role, offset_days) VALUES
        (t, 1, 'Bekräfta sista anställningsdag skriftligt', '', 'hr', -30),
        (t, 2, 'Planera överlämning av arbetsuppgifter', '', 'manager', -21),
        (t, 3, 'Avslutningssamtal', '', 'hr', -7),
        (t, 4, 'Lämna tillbaka dator, telefon, nycklar och passerkort', '', 'person', 0),
        (t, 5, 'Stäng konton och ta bort behörigheter', '', 'hr', 0),
        (t, 6, 'Slutlön, semesterersättning och tjänstgöringsintyg', '', 'hr', 14);
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE checklist_tasks;
DROP TABLE checklists;
DROP TABLE onboarding_template_tasks;
DROP TABLE onboarding_templates;
