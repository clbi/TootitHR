import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from '@tanstack/react-router'
import { ArrowDown, ArrowUp, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Badge, Button, Card, Empty, ErrorText, Field, Input, Loading, PageHeader, Select, Textarea } from '../ui/ui.tsx'
import { kindLabel, offsetText, onboardingKeys, roleLabel, useTemplates, type AssigneeRole, type Kind, type Template, type TemplateTask } from './api.ts'
import { PersonPicker } from './PersonPicker.tsx'

/** HR's list of checklist templates. */
export function Templates() {
  const templates = useTemplates()
  return (
    <div className="max-w-4xl space-y-6">
      <div className="text-sm">
        <Link to="/onboarding" className="text-brand-700 hover:underline">
          On- och offboarding
        </Link>
      </div>
      <PageHeader
        title="Mallar för checklistor"
        description="En mall är uppgifterna som ska göras när någon börjar eller slutar. Ändringar i en mall påverkar inte checklistor som redan har startats."
        actions={
          <Link to="/onboarding/templates/$templateId" params={{ templateId: 'new' }} className="rounded-md bg-brand-600 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-brand-700">
            Ny mall
          </Link>
        }
      />
      <Card>
        {templates.isPending && <Loading />}
        <ErrorText error={templates.error} />
        {templates.data?.length === 0 && <Empty>Det finns inga mallar.</Empty>}
        <ul className="-my-2 divide-y divide-slate-200">
          {templates.data?.map((t) => (
            <li key={t.id} className="py-3 text-sm">
              <Link to="/onboarding/templates/$templateId" params={{ templateId: t.id }} className="group flex items-center gap-3">
                <Badge tone={t.kind === 'onboarding' ? 'green' : 'amber'}>{kindLabel[t.kind]}</Badge>
                <span className="flex-1 font-medium group-hover:text-brand-700">{t.name}</span>
                <span className="text-slate-500">{t.taskCount} uppgifter</span>
              </Link>
            </li>
          ))}
        </ul>
      </Card>
    </div>
  )
}

/** Creates a template (templateId "new") or edits one. */
export function TemplatePage() {
  const { templateId } = useParams({ strict: false }) as { templateId: string }
  const client = useApi()
  const isNew = templateId === 'new'
  const t = useQuery({
    queryKey: onboardingKeys.template(templateId),
    queryFn: async () => throwIfError(await client.GET('/onboarding/templates/{templateId}', { params: { path: { templateId } } })),
    enabled: !isNew,
  })
  if (isNew) return <TemplateEditor key="new" />
  if (t.isPending) return <Loading />
  if (t.error) return <ErrorText error={t.error} />
  return <TemplateEditor key={t.data.id} template={t.data} />
}

const blankTask = (): TemplateTask => ({ title: '', description: '', assigneeRole: 'hr', assigneePersonId: null, offsetDays: 0 })

function TemplateEditor({ template }: { template?: Template }) {
  const client = useApi()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [kind, setKind] = useState<Kind>(template?.kind ?? 'onboarding')
  const [name, setName] = useState(template?.name ?? '')
  const [description, setDescription] = useState(template?.description ?? '')
  const [tasks, setTasks] = useState<TemplateTask[]>(template?.tasks?.length ? template.tasks : [blankTask()])
  const [confirming, setConfirming] = useState(false)

  const save = useMutation({
    mutationFn: async () => {
      const body = { kind, name, description, tasks: tasks.map((t) => ({ ...t, assigneePersonId: t.assigneeRole === 'other' ? t.assigneePersonId : null })) }
      return template
        ? throwIfError(await client.PUT('/onboarding/templates/{templateId}', { params: { path: { templateId: template.id } }, body }))
        : throwIfError(await client.POST('/onboarding/templates', { body }))
    },
    onSuccess: (saved) => {
      void qc.invalidateQueries({ queryKey: onboardingKeys.all })
      void navigate({ to: '/onboarding/templates' })
      qc.setQueryData(onboardingKeys.template(saved.id), saved)
    },
  })
  const remove = useMutation({
    mutationFn: async () => {
      if (!template) return
      const res = await client.DELETE('/onboarding/templates/{templateId}', { params: { path: { templateId: template.id } } })
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: onboardingKeys.all })
      void navigate({ to: '/onboarding/templates' })
    },
  })

  const setTask = (i: number, patch: Partial<TemplateTask>) => setTasks((ts) => ts.map((t, j) => (j === i ? { ...t, ...patch } : t)))
  const move = (i: number, d: number) =>
    setTasks((ts) => {
      const next = [...ts]
      const [t] = next.splice(i, 1)
      next.splice(i + d, 0, t)
      return next
    })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }

  return (
    <form onSubmit={submit} className="max-w-4xl space-y-6">
      <div className="text-sm">
        <Link to="/onboarding/templates" className="text-brand-700 hover:underline">
          Mallar
        </Link>
      </div>
      <PageHeader title={template ? template.name : 'Ny mall'} />
      <Card>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Namn">
            <Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={200} />
          </Field>
          <Field label="Typ" help={kind === 'onboarding' ? 'Dagar räknas från första dagen.' : 'Dagar räknas från sista dagen.'}>
            <Select value={kind} onChange={(e) => setKind(e.target.value as Kind)}>
              <option value="onboarding">Onboarding (någon börjar)</option>
              <option value="offboarding">Offboarding (någon slutar)</option>
            </Select>
          </Field>
          <Field label="Beskrivning" className="sm:col-span-2">
            <Textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={2} />
          </Field>
        </div>
      </Card>
      <Card title="Uppgifter">
        <ol className="space-y-4">
          {tasks.map((t, i) => (
            <li key={i} className="rounded-md border border-slate-200 p-3" aria-label={`Uppgift ${i + 1}`}>
              <div className="grid gap-3 sm:grid-cols-6">
                <Field label="Uppgift" className="sm:col-span-4">
                  <Input value={t.title} onChange={(e) => setTask(i, { title: e.target.value })} required maxLength={200} />
                </Field>
                <Field label="Dagar" help={offsetText(t.offsetDays, kind)} className="sm:col-span-2">
                  <Input
                    type="number"
                    min={-365}
                    max={365}
                    value={t.offsetDays}
                    onChange={(e) => setTask(i, { offsetDays: Number(e.target.value) || 0 })}
                  />
                </Field>
                <Field label="Ansvarig" className="sm:col-span-2">
                  <Select value={t.assigneeRole} onChange={(e) => setTask(i, { assigneeRole: e.target.value as AssigneeRole })}>
                    {(Object.keys(roleLabel) as AssigneeRole[]).map((r) => (
                      <option key={r} value={r}>
                        {roleLabel[r]}
                      </option>
                    ))}
                  </Select>
                </Field>
                {t.assigneeRole === 'other' && (
                  <Field label="Vem" className="sm:col-span-4">
                    <PersonPicker value={t.assigneePersonId ?? ''} onChange={(id) => setTask(i, { assigneePersonId: id || null })} initialName={t.assigneeName} />
                  </Field>
                )}
                <Field label="Beskrivning" className="sm:col-span-6">
                  <Textarea value={t.description} onChange={(e) => setTask(i, { description: e.target.value })} rows={1} />
                </Field>
              </div>
              <div className="mt-2 flex justify-end gap-1">
                <Button variant="ghost" title="Flytta upp" disabled={i === 0} onClick={() => move(i, -1)}>
                  <ArrowUp className="size-4" aria-hidden />
                  <span className="sr-only">Flytta upp</span>
                </Button>
                <Button variant="ghost" title="Flytta ner" disabled={i === tasks.length - 1} onClick={() => move(i, 1)}>
                  <ArrowDown className="size-4" aria-hidden />
                  <span className="sr-only">Flytta ner</span>
                </Button>
                <Button variant="danger" title="Ta bort uppgiften" onClick={() => setTasks((ts) => ts.filter((_, j) => j !== i))}>
                  <Trash2 className="size-4" aria-hidden />
                  <span className="sr-only">Ta bort uppgiften</span>
                </Button>
              </div>
            </li>
          ))}
        </ol>
        <Button variant="secondary" className="mt-4" onClick={() => setTasks((ts) => [...ts, blankTask()])}>
          Lägg till uppgift
        </Button>
      </Card>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" disabled={save.isPending}>
          Spara mallen
        </Button>
        <Link to="/onboarding/templates" className="rounded-md border border-slate-300 bg-white px-3.5 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50">
          Avbryt
        </Link>
        <span className="flex-1" />
        {template &&
          (confirming ? (
            <>
              <span className="text-sm text-slate-600">Ta bort mallen? Startade checklistor finns kvar.</span>
              <Button className="bg-red-600 hover:bg-red-700" disabled={remove.isPending} onClick={() => remove.mutate()}>
                Ja, ta bort
              </Button>
              <Button variant="secondary" onClick={() => setConfirming(false)}>
                Avbryt
              </Button>
            </>
          ) : (
            <Button variant="danger" onClick={() => setConfirming(true)}>
              Ta bort mallen
            </Button>
          ))}
      </div>
      <ErrorText error={save.error ?? remove.error} />
    </form>
  )
}
