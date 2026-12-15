-- Documents about a person (internal/documents).

-- name: ReportIDs :many
-- The persons below manager in the reporting line, at any depth.
WITH RECURSIVE reports (id, depth) AS (
    SELECT p.id, 1 FROM people p WHERE p.manager_id = @manager_id::uuid
    UNION ALL
    SELECT p.id, r.depth + 1 FROM people p JOIN reports r ON p.manager_id = r.id
    WHERE r.depth < 50
)
SELECT DISTINCT id FROM reports;

-- name: ListDocuments :many
-- Documents the viewer may see. see_all is true for HR; otherwise the viewer
-- sees their own documents (except HR-only ones) and the manager-visible
-- documents of their reports.
SELECT d.id, d.person_id, d.category, d.visibility, d.name, d.content_type, d.size,
       d.uploaded_by, d.created_at,
       trim(p.first_name || ' ' || p.last_name)::text AS person_name,
       coalesce(u.name, '')::text AS uploaded_by_name
FROM documents d
JOIN people p ON p.id = d.person_id
LEFT JOIN users u ON u.id = d.uploaded_by
WHERE (sqlc.narg(person_id)::uuid IS NULL OR d.person_id = sqlc.narg(person_id)::uuid)
  AND (@see_all::bool
       OR (d.person_id = @me::uuid AND d.visibility <> 'hr')
       OR (d.visibility = 'manager' AND d.person_id = ANY (@reports::uuid[])))
ORDER BY d.created_at DESC, d.id
LIMIT 500;

-- name: GetDocument :one
SELECT d.id, d.person_id, d.category, d.visibility, d.name, d.content_type, d.size,
       d.uploaded_by, d.created_at,
       trim(p.first_name || ' ' || p.last_name)::text AS person_name,
       coalesce(u.name, '')::text AS uploaded_by_name
FROM documents d
JOIN people p ON p.id = d.person_id
LEFT JOIN users u ON u.id = d.uploaded_by
WHERE d.id = $1;

-- name: GetDocumentContent :one
SELECT data FROM document_contents WHERE document_id = $1;

-- name: InsertDocument :one
INSERT INTO documents (person_id, category, visibility, name, content_type, size, sha256, uploaded_by)
VALUES (@person_id, @category, @visibility, @name, @content_type, @size, @sha256, @uploaded_by)
RETURNING id, created_at;

-- name: InsertDocumentContent :exec
INSERT INTO document_contents (document_id, data) VALUES (@document_id, @data);

-- name: UpdateDocument :exec
UPDATE documents SET name = @name, category = @category, visibility = @visibility WHERE id = @id;

-- name: DeleteDocument :exec
DELETE FROM documents WHERE id = $1;

-- name: PeopleNamed :many
-- id and name of persons; all of them when see_all, else those in ids.
SELECT id, trim(first_name || ' ' || last_name)::text AS name, email
FROM people
WHERE @see_all::bool OR id = ANY (@ids::uuid[])
ORDER BY lower(first_name), lower(last_name), id;
