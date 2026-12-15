-- +goose Up

-- Reviews (track 4, docs/plan.md): scheduled conversations between a
-- person and their manager, with notes, and the person's goals.
CREATE TABLE reviews (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    person_id     uuid NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    -- Who holds the conversation, usually the person's manager.
    holder_id     uuid REFERENCES people (id) ON DELETE SET NULL,
    kind          text NOT NULL DEFAULT 'development'
        CHECK (kind IN ('development', 'salary', 'follow_up')),
    status        text NOT NULL DEFAULT 'planned'
        CHECK (status IN ('planned', 'held', 'cancelled')),
    scheduled_at  timestamptz,
    -- The person's own preparation; managers and HR read it.
    preparation   text NOT NULL DEFAULT '',
    -- Notes from the conversation, shared with the person.
    notes         text NOT NULL DEFAULT '',
    -- Notes for managers and HR only.
    manager_notes text NOT NULL DEFAULT '',
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reviews_person_idx ON reviews (person_id, scheduled_at DESC);
CREATE INDEX reviews_holder_idx ON reviews (holder_id);

-- A person's goals, usually set in a review.
CREATE TABLE goals (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    person_id   uuid NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    review_id   uuid REFERENCES reviews (id) ON DELETE SET NULL,
    title       text NOT NULL CHECK (title <> ''),
    description text NOT NULL DEFAULT '',
    due_date    date,
    status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'done', 'dropped')),
    -- The person's own comment on how it goes.
    progress    text NOT NULL DEFAULT '',
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX goals_person_idx ON goals (person_id, status);
CREATE INDEX goals_review_idx ON goals (review_id);

-- +goose Down
DROP TABLE goals;
DROP TABLE reviews;
