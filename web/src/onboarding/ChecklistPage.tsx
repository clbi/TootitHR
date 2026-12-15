import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from '@tanstack/react-router'
import clsx from 'clsx'
import { useState, type FormEvent } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { errorMessage, useApi } from '../lib/api.ts'
import { formatDate, formatDateTime } from '../lib/format.ts'
import { Badge, Button, Card, ErrorText, Field, Input, Loading, PageHeader, Select, Textarea } from '../ui/ui.tsx'
import { assigneeText, kindLabel, onboardingKeys, roleLabel, type AssigneeRole, type Checklist, type ChecklistTask } from './api.ts'
import { DueDate } from './DueDate.tsx'
import { PersonPicker } from './PersonPicker.tsx'

/** One checklist: its tasks, who does them and when, with ticks. */
export function ChecklistPage() {
  const { checklistId } = useParams({ strict: false }) as { checklistId: string }
  const client = useApi()
  const c = useQuery({
    queryKey: onboardingKeys.checklist(checklistId),
    queryFn: async () => throwIfError(await client.GET('/onboarding/checklists/{checklistId}', { params: { path: { checklistId } } })),
  })
  if (c.isPending) return <Loading />
  if (c.error) return <ErrorText error={c.error} />
  return <ChecklistView checklist={c.data} />
}

function ChecklistView({ checklist: c }: { checklist: Checklist }) {
  const [adding, setAdding] = useState(false)
  const tasks = c.tasks ?? []
  const open = tasks.filter((t) => !t.done)
  const done = tasks.filter((t) => t.done)
  return (
    <div className="max-w-4xl space-y-6">
      <div className="text-sm">
        <Link to="/onboarding" className="text-brand-700 hover:underline">
          On- och offboarding
        </Link>
      </div>
      <PageHeader
        title={`${c.person.name || c.person.email}`}
        description={
          <>
            <Badge tone={c.kind === 'onboarding' ? 'green' : 'amber'}>{kindLabel[c.kind]}</Badge> {c.name} ·{' '}
            {c.kind === 'onboarding' ? 'Första dag' : 'Sista dag'} {formatDate(c.anchorDate)} · {c.doneCount} av {c.taskCount} klara
          </>
        }
        actions={c.canManage && !adding && <Button onClick={() => setAdding(true)}>Lägg till uppgift</Button>}
      />
      {adding && <TaskForm checklist={c} onClose={() => setAdding(false)} />}
      <Card title="Att göra">
        {open.length === 0 ? (
          <p className="text-sm text-slate-500">Alla uppgifter är klara.</p>
        ) : (
          <ul className="-my-2 divide-y divide-slate-200">
            {open.map((t) => (
              <TaskRow key={t.id} checklist={c} task={t} />
            ))}
          </ul>
        )}
      </Card>
      {done.length > 0 && (
        <Card title="Klart">
          <ul className="-my-2 divide-y divide-slate-200">
            {done.map((t) => (
              <TaskRow key={t.id} checklist={c} task={t} />
            ))}
          </ul>
        </Card>
      )}
      {c.canManage && <RemoveChecklist checklist={c} />}
    </div>
  )
}

function useRefresh(c: Checklist) {
  const qc = useQueryClient()
  return (data?: Checklist) => {
    if (data) qc.setQueryData(onboardingKeys.checklist(c.id), data)
    void qc.invalidateQueries({ queryKey: onboardingKeys.all })
  }
}

function TaskRow({ checklist, task }: { checklist: Checklist; task: ChecklistTask }) {
  const client = useApi()
  const refresh = useRefresh(checklist)
  const [editing, setEditing] = useState(false)
  const path = { params: { path: { taskId: task.id } } }
  const tick = useMutation({
    mutationFn: async (done: boolean) => throwIfError(await client.PATCH('/onboarding/tasks/{taskId}', { ...path, body: { done } })),
    onSuccess: refresh,
  })
  const remove = useMutation({
    mutationFn: async () => {
      const res = await client.DELETE('/onboarding/tasks/{taskId}', path)
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: () => refresh(),
  })
  if (editing) return <TaskForm checklist={checklist} task={task} onClose={() => setEditing(false)} />
  return (
    <li className="flex items-start gap-3 py-3 text-sm">
      <input
        type="checkbox"
        className="mt-0.5 size-4 accent-brand-600"
        aria-label={`Klar: ${task.title}`}
        checked={task.done}
        disabled={!task.canTick || tick.isPending}
        onChange={(e) => tick.mutate(e.target.checked)}
      />
      <div className="min-w-0 flex-1">
        <div className={clsx('font-medium', task.done && 'text-slate-500 line-through')}>{task.title}</div>
        {task.description && <p className="mt-0.5 whitespace-pre-line text-slate-600">{task.description}</p>}
        <div className="mt-1 text-slate-500">
          {assigneeText(task.assigneeRole, task.assignee?.name)}
          {task.done && task.doneAt && (
            <>
              {' '}
              · klar {formatDateTime(task.doneAt)}
              {task.doneByName && ` av ${task.doneByName}`}
            </>
          )}
        </div>
        {(tick.error ?? remove.error) && <p className="mt-1 text-red-600">{errorMessage(tick.error ?? remove.error)}</p>}
      </div>
      <div className="flex shrink-0 flex-col items-end gap-1">
        <DueDate date={task.dueDate} done={task.done} />
        {checklist.canManage && (
          <span className="flex gap-1">
            <Button variant="ghost" className="px-2 py-0.5 text-xs" onClick={() => setEditing(true)}>
              Ändra
            </Button>
            <Button variant="danger" className="px-2 py-0.5 text-xs" disabled={remove.isPending} onClick={() => remove.mutate()}>
              Ta bort
            </Button>
          </span>
        )}
      </div>
    </li>
  )
}

/** Adds a task, or changes one. */
function TaskForm({ checklist, task, onClose }: { checklist: Checklist; task?: ChecklistTask; onClose: () => void }) {
  const client = useApi()
  const refresh = useRefresh(checklist)
  const [title, setTitle] = useState(task?.title ?? '')
  const [description, setDescription] = useState(task?.description ?? '')
  const [role, setRole] = useState<AssigneeRole>(task?.assigneeRole ?? 'hr')
  const [other, setOther] = useState<string>(task?.assigneeRole === 'other' ? (task.assignee?.id ?? '') : '')
  const [dueDate, setDueDate] = useState(task?.dueDate ?? checklist.anchorDate)
  const save = useMutation({
    mutationFn: async () => {
      const body: Schemas['ChecklistTaskInput'] = { title, description, dueDate, assigneeRole: role, ...(role === 'other' ? { assigneePersonId: other } : {}) }
      return task
        ? throwIfError(await client.PATCH('/onboarding/tasks/{taskId}', { params: { path: { taskId: task.id } }, body }))
        : throwIfError(await client.POST('/onboarding/checklists/{checklistId}/tasks', { params: { path: { checklistId: checklist.id } }, body }))
    },
    onSuccess: (data) => {
      refresh(data)
      onClose()
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }
  const form = (
    <form onSubmit={submit} className="grid gap-3 sm:grid-cols-2">
      <Field label="Uppgift" className="sm:col-span-2">
        <Input value={title} onChange={(e) => setTitle(e.target.value)} required maxLength={200} />
      </Field>
      <Field label="Beskrivning" className="sm:col-span-2">
        <Textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={2} />
      </Field>
      <Field label="Ansvarig">
        <Select value={role} onChange={(e) => setRole(e.target.value as AssigneeRole)}>
          {(Object.keys(roleLabel) as AssigneeRole[]).map((r) => (
            <option key={r} value={r}>
              {roleLabel[r]}
            </option>
          ))}
        </Select>
      </Field>
      {role === 'other' ? (
        <Field label="Vem">
          <PersonPicker value={other} onChange={setOther} initialName={task?.assignee?.name} />
        </Field>
      ) : (
        <span className="hidden sm:block" />
      )}
      <Field label="Klar senast">
        <Input type="date" value={dueDate} onChange={(e) => setDueDate(e.target.value)} required />
      </Field>
      <div className="flex items-end gap-2">
        <Button type="submit" disabled={save.isPending || (role === 'other' && !other)}>
          Spara
        </Button>
        <Button variant="secondary" onClick={onClose}>
          Avbryt
        </Button>
      </div>
      <div className="sm:col-span-2">
        <ErrorText error={save.error} />
      </div>
    </form>
  )
  return task ? <li className="py-3">{form}</li> : <Card title="Ny uppgift">{form}</Card>
}

function RemoveChecklist({ checklist }: { checklist: Checklist }) {
  const client = useApi()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [confirming, setConfirming] = useState(false)
  const remove = useMutation({
    mutationFn: async () => {
      const res = await client.DELETE('/onboarding/checklists/{checklistId}', { params: { path: { checklistId: checklist.id } } })
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: onboardingKeys.all })
      void navigate({ to: '/onboarding' })
    },
  })
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm">
      {confirming ? (
        <>
          <span className="text-slate-600">Ta bort checklistan och alla dess uppgifter?</span>
          <Button className="bg-red-600 hover:bg-red-700" disabled={remove.isPending} onClick={() => remove.mutate()}>
            Ja, ta bort
          </Button>
          <Button variant="secondary" onClick={() => setConfirming(false)}>
            Avbryt
          </Button>
        </>
      ) : (
        <Button variant="danger" onClick={() => setConfirming(true)}>
          Ta bort checklistan
        </Button>
      )}
      <ErrorText error={remove.error} />
    </div>
  )
}
