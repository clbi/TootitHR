import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { useState, type FormEvent } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi, useCurrentUser } from '../lib/api.ts'
import { formatDate } from '../lib/format.ts'
import { isHR } from '../nav.ts'
import { Badge, Button, Card, Empty, ErrorText, Field, Input, Loading, PageHeader, Select } from '../ui/ui.tsx'
import { kindLabel, onboardingKeys, useTemplates, type Checklist } from './api.ts'
import { DueDate } from './DueDate.tsx'

type State = 'open' | 'done' | 'all'

const stateLabel: Record<State, string> = { open: 'Pågående', done: 'Klara', all: 'Alla' }

/**
 * On- and offboarding checklists the person may see: HR sees all, managers
 * those of their reports, everyone their own. HR and managers start new
 * ones from a template.
 */
export function Checklists() {
  const client = useApi()
  const me = useCurrentUser()
  const [state, setState] = useState<State>('open')
  const [starting, setStarting] = useState(false)
  const list = useQuery({
    queryKey: onboardingKeys.checklists(state),
    queryFn: async () => throwIfError(await client.GET('/onboarding/checklists', { params: { query: { state } } })),
  })
  return (
    <div className="max-w-5xl space-y-6">
      <PageHeader
        title="On- och offboarding"
        description="Checklistor för den som börjar eller slutar, med uppgifter för HR, chef och personen själv."
        actions={
          <>
            {isHR(me) && (
              <Link to="/onboarding/templates" className="rounded-md px-3 py-1.5 text-sm font-medium text-slate-600 hover:bg-slate-100">
                Mallar
              </Link>
            )}
            {!starting && <Button onClick={() => setStarting(true)}>Starta checklista</Button>}
          </>
        }
      />
      {starting && <StartChecklist onClose={() => setStarting(false)} />}
      <Card>
        <div className="mb-3 flex gap-1" role="group" aria-label="Visa">
          {(Object.keys(stateLabel) as State[]).map((s) => (
            <Button key={s} variant={s === state ? 'secondary' : 'ghost'} aria-pressed={s === state} onClick={() => setState(s)}>
              {stateLabel[s]}
            </Button>
          ))}
        </div>
        {list.isPending && <Loading />}
        <ErrorText error={list.error} />
        {list.data?.length === 0 && <Empty>Inga checklistor här.</Empty>}
        {!!list.data?.length && (
          <ul className="-my-2 divide-y divide-slate-200">
            {list.data.map((c) => (
              <ChecklistRow key={c.id} checklist={c} />
            ))}
          </ul>
        )}
      </Card>
    </div>
  )
}

function ChecklistRow({ checklist: c }: { checklist: Checklist }) {
  const pct = c.taskCount ? Math.round((100 * c.doneCount) / c.taskCount) : 100
  return (
    <li className="py-3 text-sm">
      <Link to="/onboarding/checklists/$checklistId" params={{ checklistId: c.id }} className="group flex flex-wrap items-center gap-x-4 gap-y-1">
        <span className="min-w-0 flex-1 basis-64">
          <span className="font-medium group-hover:text-brand-700">{c.person.name || c.person.email}</span>
          <span className="ml-2 text-slate-500">{c.name}</span>
          <span className="ml-2">
            <Badge tone={c.kind === 'onboarding' ? 'green' : 'amber'}>{kindLabel[c.kind]}</Badge>
          </span>
        </span>
        <span className="w-36 text-slate-500">
          {c.kind === 'onboarding' ? 'Börjar' : 'Slutar'} {formatDate(c.anchorDate)}
        </span>
        <span className="flex w-40 items-center gap-2" title={`${c.doneCount} av ${c.taskCount} klara`}>
          <span className="h-1.5 flex-1 overflow-hidden rounded bg-slate-100">
            <span className="block h-full bg-brand-600" style={{ width: `${pct}%` }} />
          </span>
          <span className="tabular-nums text-slate-500">
            {c.doneCount}/{c.taskCount}
          </span>
        </span>
        <span className="w-32 text-right">{c.nextDue ? <DueDate date={c.nextDue} /> : <Badge tone="green">Klar</Badge>}</span>
      </Link>
    </li>
  )
}

function StartChecklist({ onClose }: { onClose: () => void }) {
  const client = useApi()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const templates = useTemplates()
  const [q, setQ] = useState('')
  const [personId, setPersonId] = useState('')
  const [templateId, setTemplateId] = useState('')
  const [anchorDate, setAnchorDate] = useState('')
  const people = useQuery({
    queryKey: onboardingKeys.people(q),
    queryFn: async () => throwIfError(await client.GET('/onboarding/people', { params: { query: { q } } })),
  })
  const person = people.data?.find((p) => p.id === personId)
  const template = templates.data?.find((t) => t.id === templateId) ?? templates.data?.[0]
  const defaultAnchor = template?.kind === 'offboarding' ? person?.endDate : person?.startDate
  const start = useMutation({
    mutationFn: async () =>
      throwIfError(
        await client.POST('/onboarding/checklists', {
          body: { personId, templateId: template?.id ?? '', ...(anchorDate ? { anchorDate } : {}) },
        }),
      ),
    onSuccess: (c) => {
      void qc.invalidateQueries({ queryKey: onboardingKeys.all })
      void navigate({ to: '/onboarding/checklists/$checklistId', params: { checklistId: c.id } })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    start.mutate()
  }
  return (
    <Card title="Starta checklista">
      <form onSubmit={submit} className="grid gap-4 sm:grid-cols-2">
        <Field label="Sök person">
          <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Namn eller e-post" />
        </Field>
        <Field label="Person">
          <Select value={personId} onChange={(e) => setPersonId(e.target.value)} required>
            <option value="">Välj…</option>
            {people.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name || p.email}
                {p.title ? ` – ${p.title}` : ''}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="Mall">
          <Select value={template?.id ?? ''} onChange={(e) => setTemplateId(e.target.value)} required>
            {templates.data?.map((t) => (
              <option key={t.id} value={t.id}>
                {kindLabel[t.kind]}: {t.name} ({t.taskCount} uppgifter)
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={template?.kind === 'offboarding' ? 'Sista dag' : 'Första dag'}
          help={defaultAnchor ? `Lämna tomt för personens datum i registret (${formatDate(defaultAnchor)}).` : 'Förfallodatum räknas från det här datumet.'}
        >
          <Input type="date" value={anchorDate} onChange={(e) => setAnchorDate(e.target.value)} required={!defaultAnchor} />
        </Field>
        <div className="flex items-center gap-2 sm:col-span-2">
          <Button type="submit" disabled={start.isPending || !personId || !template}>
            Starta
          </Button>
          <Button variant="secondary" onClick={onClose}>
            Avbryt
          </Button>
          <ErrorText error={start.error ?? people.error ?? templates.error} />
        </div>
        {people.data?.length === 0 && !q && (
          <p className="text-sm text-slate-500 sm:col-span-2">Det finns ingen du kan starta en checklista för. Chefer startar för sina medarbetare och HR för alla.</p>
        )}
      </form>
    </Card>
  )
}
