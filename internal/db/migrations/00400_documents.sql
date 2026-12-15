-- +goose Up

-- Documents about a person (track 4, docs/plan.md): contracts,
-- certificates, review notes. The file itself is in document_contents, so
-- listing documents never reads the bytes. See docs/adr/0003.
CREATE TABLE documents (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    person_id    uuid NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    category     text NOT NULL DEFAULT 'other'
        CHECK (category IN ('contract', 'certificate', 'review', 'other')),
    -- Who besides HR sees it: the person ('person'), also their managers
    -- ('manager'), or HR alone ('hr').
    visibility   text NOT NULL DEFAULT 'person'
        CHECK (visibility IN ('person', 'manager', 'hr')),
    name         text NOT NULL CHECK (name <> ''),
    content_type text NOT NULL,
    size         bigint NOT NULL CHECK (size >= 0),
    sha256       bytea NOT NULL,
    uploaded_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX documents_person_idx ON documents (person_id, created_at DESC);

CREATE TABLE document_contents (
    document_id uuid PRIMARY KEY REFERENCES documents (id) ON DELETE CASCADE,
    data        bytea NOT NULL
);

-- +goose Down
DROP TABLE document_contents;
DROP TABLE documents;
