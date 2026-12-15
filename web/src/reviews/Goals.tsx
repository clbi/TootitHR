import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Check, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { formatDate } from '../lib/format.ts'
import { Badge, Button, Empty, ErrorText, Field, Input, Select, Textarea } from '../ui/ui.tsx'
import { goalStatusLabels, reviewKeys, type GoalStatus } from './labels.ts'

type Goal = Schemas['Goal']

/** A person's goals with progress, and a form to add one. */
export function GoalList({ goals, personId, reviewId }: { goals: Goal[]; personId: string; reviewId?: string }) {
  return (
    <div className="space-y-4">
      {goals.length === 0 ? (
        <Empty>Inga mål än.</Empty>
      ) : (
        <ul className="-my-2 divide-y divide-slate-200">
          {goals.map((g) => (
            <GoalRow key={g.id} goal={g} />
          ))}
        </ul>
      )}
      <AddGoal personId={personId} reviewId={reviewId} />
    </div>
  )
}

const tones: Record<GoalStatus, 'brand' | 'green' | 'slate'> = { open: 'brand', done: 'green', dropped: 'slate' }

function GoalRow({ goal }: { goal: Goal }) {
  const client = useApi()
  const qc = useQueryClient()
  const [editing, setEditing] = useState(false)
  const [progress, setProgress] = useState(goal.progress)
  const path = { params: { path: { goalId: goal.id } } }
  const refresh = () => void qc.invalidateQueries({ queryKey: reviewKeys.all })
  const update = useMutation({
    mutationFn: async (body: Schemas['UpdateGoalRequest']) => throwIfError(await client.PATCH('/goals/{goalId}', { ...path, body })),
    onSuccess: () => {
      setEditing(false)
      refresh()
    },
  })
  const remove = useMutation({
    mutationFn: async () => {
      const res = await client.DELETE('/goals/{goalId}', path)
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: refresh,
  })
  return (
    <li className="py-3 text-sm">
      <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
        <span className="min-w-0 flex-1 basis-64">
          <span className="font-medium">{goal.title}</span>
          <span className="ml-2">
            <Badge tone={tones[goal.status]}>{goalStatusLabels[goal.status]}</Badge>
          </span>
          {goal.dueDate && <span className="ml-2 text-xs text-slate-500">senast {formatDate(goal.dueDate)}</span>}
          {goal.description && <span className="mt-1 block whitespace-pre-wrap text-slate-600">{goal.description}</span>}
          {goal.progress && !editing && <span className="mt-1 block whitespace-pre-wrap text-slate-500">Lägesrapport: {goal.progress}</span>}
        </span>
        <span className="flex flex-wrap items-center gap-1">
          <Select
            aria-label={`Status för ${goal.title}`}
            value={goal.status}
            disabled={update.isPending}
            onChange={(e) => update.mutate({ status: e.target.value as GoalStatus })}
          >
            {Object.entries(goalStatusLabels).map(([v, label]) => (
              <option key={v} value={v}>
                {label}
              </option>
            ))}
          </Select>
          <Button variant="ghost" onClick={() => setEditing((e) => !e)}>
            Lägesrapport
          </Button>
          <Button variant="danger" aria-label={`Ta bort målet ${goal.title}`} disabled={remove.isPending} onClick={() => remove.mutate()}>
            <Trash2 className="size-4" aria-hidden />
          </Button>
        </span>
      </div>
      {editing && (
        <div className="mt-2 flex flex-wrap items-end gap-2">
          <Textarea aria-label="Lägesrapport" rows={2} className="min-w-0 flex-1" value={progress} onChange={(e) => setProgress(e.target.value)} />
          <Button disabled={update.isPending} onClick={() => update.mutate({ progress })}>
            <Check className="size-4" aria-hidden />
            Spara
          </Button>
        </div>
      )}
      <ErrorText error={update.error ?? remove.error} />
    </li>
  )
}

function AddGoal({ personId, reviewId }: { personId: string; reviewId?: string }) {
  const client = useApi()
  const qc = useQueryClient()
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [dueDate, setDueDate] = useState('')
  const add = useMutation({
    mutationFn: async (body: Schemas['CreateGoalRequest']) => throwIfError(await client.POST('/goals', { body })),
    onSuccess: () => {
      setTitle('')
      setDescription('')
      setDueDate('')
      void qc.invalidateQueries({ queryKey: reviewKeys.all })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    add.mutate({ personId, reviewId, title: title.trim(), description: description.trim() || undefined, dueDate: dueDate || undefined })
  }
  return (
    <form onSubmit={submit} className="flex flex-wrap items-end gap-3 rounded-md bg-slate-50 p-3">
      <Field label="Nytt mål" className="min-w-0 flex-1 basis-56">
        <Input required value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Till exempel: leda ett kundprojekt" />
      </Field>
      <Field label="Klart senast">
        <Input type="date" value={dueDate} onChange={(e) => setDueDate(e.target.value)} />
      </Field>
      <Field label="Beskrivning" className="basis-full">
        <Textarea rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
      </Field>
      <Button type="submit" disabled={!title.trim() || add.isPending}>
        Lägg till mål
      </Button>
      <ErrorText error={add.error} />
    </form>
  )
}
