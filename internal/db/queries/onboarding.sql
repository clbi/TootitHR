-- On- and offboarding (internal/onboarding).

-- name: ListOnboardingTemplates :many
SELECT t.*, (SELECT count(*) FROM onboarding_template_tasks tt WHERE tt.template_id = t.id)::int AS task_count
FROM onboarding_templates t
ORDER BY t.kind, lower(t.name);

-- name: GetOnboardingTemplate :one
SELECT * FROM onboarding_templates WHERE id = $1;

-- name: ListOnboardingTemplateTasks :many
SELECT tt.*, coalesce(trim(p.first_name || ' ' || p.last_name), '')::text AS assignee_name
FROM onboarding_template_tasks tt
LEFT JOIN people p ON p.id = tt.assignee_person_id
WHERE tt.template_id = $1
ORDER BY tt.position;

-- name: InsertOnboardingTemplate :one
INSERT INTO onboarding_templates (kind, name, description) VALUES (@kind, @name, @description)
RETURNING *;

-- name: UpdateOnboardingTemplate :one
UPDATE onboarding_templates SET kind = @kind, name = @name, description = @description, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: DeleteOnboardingTemplate :execrows
DELETE FROM onboarding_templates WHERE id = $1;

-- name: DeleteOnboardingTemplateTasks :exec
DELETE FROM onboarding_template_tasks WHERE template_id = $1;

-- name: InsertOnboardingTemplateTask :exec
INSERT INTO onboarding_template_tasks (template_id, position, title, description, assignee_role, assignee_person_id, offset_days)
VALUES (@template_id, @position, @title, @description, @assignee_role, @assignee_person_id, @offset_days);

-- name: InsertChecklist :one
INSERT INTO checklists (person_id, template_id, kind, name, anchor_date, created_by)
VALUES (@person_id, @template_id, @kind, @name, @anchor_date, @created_by)
RETURNING *;

-- name: InsertChecklistTask :one
INSERT INTO checklist_tasks (checklist_id, position, title, description, assignee_role, assignee_person_id, due_date)
VALUES (@checklist_id, @position, @title, @description, @assignee_role, @assignee_person_id, @due_date)
RETURNING *;

-- name: NextChecklistTaskPosition :one
SELECT coalesce(max(position), 0)::int + 1 FROM checklist_tasks WHERE checklist_id = $1;

-- name: ListChecklists :many
-- Checklists the viewer may see: all of them (@see_all, for HR), those of the
-- viewer and of everyone below them in the reporting line, and those where
-- the viewer has a task. @state is open, done or all.
WITH RECURSIVE below (id, depth) AS (
    SELECT p.id, 0 FROM people p WHERE p.id = sqlc.narg(viewer)::uuid
    UNION ALL
    SELECT p.id, b.depth + 1 FROM people p JOIN below b ON p.manager_id = b.id
    WHERE b.depth < 50
),
counts AS (
    SELECT ct.checklist_id,
           count(*)::int AS task_count,
           (count(*) FILTER (WHERE ct.done_at IS NOT NULL))::int AS done_count,
           min(ct.due_date) FILTER (WHERE ct.done_at IS NULL) AS next_due
    FROM checklist_tasks ct
    GROUP BY ct.checklist_id
)
SELECT c.*,
       p.first_name, p.last_name, p.email AS person_email, p.title AS person_title,
       coalesce(n.task_count, 0)::int AS task_count,
       coalesce(n.done_count, 0)::int AS done_count,
       n.next_due::date AS next_due
FROM checklists c
JOIN people p ON p.id = c.person_id
LEFT JOIN counts n ON n.checklist_id = c.id
WHERE (@see_all::boolean
       OR c.person_id IN (SELECT id FROM below)
       OR EXISTS (SELECT 1 FROM checklist_tasks t WHERE t.checklist_id = c.id AND t.assignee_person_id = sqlc.narg(viewer)::uuid))
  AND (sqlc.narg(person_id)::uuid IS NULL OR c.person_id = sqlc.narg(person_id)::uuid)
  AND (@state::text = 'all'
       OR (@state::text = 'open' AND coalesce(n.done_count, 0) < coalesce(n.task_count, 0))
       OR (@state::text = 'done' AND coalesce(n.done_count, 0) = coalesce(n.task_count, 0)))
ORDER BY c.anchor_date DESC, c.created_at DESC
LIMIT 500;

-- name: GetChecklist :one
SELECT c.*, p.first_name, p.last_name, p.email AS person_email, p.title AS person_title, p.manager_id AS person_manager_id
FROM checklists c
JOIN people p ON p.id = c.person_id
WHERE c.id = $1;

-- name: ListChecklistTasks :many
SELECT ct.*,
       coalesce(trim(a.first_name || ' ' || a.last_name), '')::text AS assignee_name,
       coalesce(u.name, '')::text AS done_by_name
FROM checklist_tasks ct
LEFT JOIN people a ON a.id = ct.assignee_person_id
LEFT JOIN users u ON u.id = ct.done_by
WHERE ct.checklist_id = $1
ORDER BY ct.due_date, ct.position;

-- name: GetChecklistTask :one
SELECT * FROM checklist_tasks WHERE id = $1;

-- name: SetChecklistTaskDone :one
UPDATE checklist_tasks
SET done_at = CASE WHEN @done::boolean THEN coalesce(done_at, now()) END,
    done_by = CASE WHEN @done::boolean THEN coalesce(done_by, @done_by) END
WHERE id = @id
RETURNING *;

-- name: UpdateChecklistTaskPlan :one
UPDATE checklist_tasks
SET title = @title, description = @description, due_date = @due_date,
    assignee_role = @assignee_role, assignee_person_id = @assignee_person_id,
    reminded_on = NULL
WHERE id = @id
RETURNING *;

-- name: DeleteChecklistTask :execrows
DELETE FROM checklist_tasks WHERE id = $1;

-- name: TouchChecklist :exec
UPDATE checklists SET updated_at = now() WHERE id = $1;

-- name: DeleteChecklist :execrows
DELETE FROM checklists WHERE id = $1;

-- name: MyChecklistTasks :many
-- Open tasks for the viewer: those assigned to them, and for HR staff also
-- tasks without an assignee (HR tasks, and manager tasks for a person who
-- has no manager).
SELECT ct.*, c.name AS checklist_name, c.kind, c.person_id,
       p.first_name, p.last_name
FROM checklist_tasks ct
JOIN checklists c ON c.id = ct.checklist_id
JOIN people p ON p.id = c.person_id
WHERE ct.done_at IS NULL
  AND (ct.assignee_person_id = sqlc.narg(viewer)::uuid
       OR (@is_hr::boolean AND ct.assignee_person_id IS NULL))
ORDER BY ct.due_date, c.name, ct.position
LIMIT 500;

-- name: TasksToRemind :many
-- Open tasks due on or before @horizon that have not been reminded about
-- today, with where the reminder goes.
SELECT ct.id, ct.title, ct.due_date, ct.assignee_role,
       c.id AS checklist_id, c.name AS checklist_name,
       p.first_name, p.last_name,
       coalesce(a.email, '')::text AS assignee_email
FROM checklist_tasks ct
JOIN checklists c ON c.id = ct.checklist_id
JOIN people p ON p.id = c.person_id
LEFT JOIN people a ON a.id = ct.assignee_person_id
WHERE ct.done_at IS NULL
  AND ct.due_date <= @horizon::date
  AND (ct.reminded_on IS NULL OR ct.reminded_on < @today::date)
ORDER BY ct.due_date, ct.id;

-- name: MarkTasksReminded :exec
UPDATE checklist_tasks SET reminded_on = @today::date WHERE id = ANY(@ids::uuid[]);

-- name: HRUserEmails :many
SELECT email FROM users WHERE is_hr AND disabled_at IS NULL ORDER BY lower(email);

-- name: OnboardingPeople :many
-- People the viewer may start a checklist for: everyone (@see_all, for HR), or
-- those below the viewer in the reporting line.
WITH RECURSIVE below (id, depth) AS (
    SELECT p.id, 0 FROM people p WHERE p.manager_id = sqlc.narg(viewer)::uuid
    UNION ALL
    SELECT p.id, b.depth + 1 FROM people p JOIN below b ON p.manager_id = b.id
    WHERE b.depth < 50
)
SELECT p.id, p.first_name, p.last_name, p.email, p.title, p.start_date, p.end_date
FROM people p
WHERE (@see_all::boolean OR p.id IN (SELECT id FROM below))
  AND (@q::text = '' OR (p.first_name || ' ' || p.last_name || ' ' || p.email) ILIKE '%' || @q::text || '%')
ORDER BY lower(p.first_name), lower(p.last_name)
LIMIT 50;
