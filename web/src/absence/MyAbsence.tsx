import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Badge, Button, Card, Empty, ErrorText, Field, Input, Loading, PageHeader, Select, Textarea } from '../ui/ui.tsx'
import { absenceKeys, formatDays, isoDate, period, statusLabel, statusTone, useBalance, useKindNames, useKinds, type Absence, type KindCode } from './shared.ts'

/**
 * The person's own absence: vacation balance, a form to request leave or
 * report sick, and this year's absences with cancel and "back at work".
 */
export function MyAbsence() {
  const client = useApi()
  const [year] = useState(() => new Date().getFullYear())
  const query = { from: `${year}-01-01`, to: `${year}-12-31` }
  const list = useQuery({
    queryKey: absenceKeys.list(query),
    queryFn: async () => throwIfError(await client.GET('/absences', { params: { query } })),
  })
  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader title="Min frånvaro" description="Ansök om ledighet, sjukanmäl dig och se ditt semestersaldo." />
      <div className="grid gap-6 lg:grid-cols-[1fr_18rem]">
        <NewAbsence />
        <BalanceCard year={year} />
      </div>
      <Card title={`Frånvaro ${year}`}>
        {list.isPending && <Loading />}
        <ErrorText error={list.error} />
        {list.data && list.data.absences.length === 0 && <Empty>Ingen frånvaro registrerad i år.</Empty>}
        {list.data && list.data.absences.length > 0 && (
          <ul className="-my-2 divide-y divide-slate-200">
            {[...list.data.absences].reverse().map((a) => (
              <AbsenceRow key={a.id} absence={a} />
            ))}
          </ul>
        )}
      </Card>
    </div>
  )
}

function BalanceCard({ year }: { year: number }) {
  const balance = useBalance(year)
  const b = balance.data
  return (
    <Card title={`Semester ${year}`}>
      {balance.isPending && <Loading />}
      <ErrorText error={balance.error} />
      {b && (
        <dl className="space-y-1 text-sm">
          <div className="flex justify-between">
            <dt className="text-slate-600">Kvar att ta ut</dt>
            <dd className="text-lg font-semibold">{formatDays(b.remainingDays)}</dd>
          </div>
          <div className="flex justify-between text-slate-600">
            <dt>Årets dagar</dt>
            <dd>{formatDays(b.entitledDays)}</dd>
          </div>
          {b.carriedDays > 0 && (
            <div className="flex justify-between text-slate-600">
              <dt>Sparade dagar</dt>
              <dd>{formatDays(b.carriedDays)}</dd>
            </div>
          )}
          <div className="flex justify-between text-slate-600">
            <dt>Godkänd semester</dt>
            <dd>{formatDays(b.usedDays)}</dd>
          </div>
          {b.pendingDays > 0 && (
            <div className="flex justify-between text-slate-600">
              <dt>Väntar på attest</dt>
              <dd>{formatDays(b.pendingDays)}</dd>
            </div>
          )}
        </dl>
      )}
    </Card>
  )
}

function NewAbsence() {
  const client = useApi()
  const qc = useQueryClient()
  const kinds = useKinds()
  const [kind, setKind] = useState<KindCode>('vacation')
  const [startDate, setStart] = useState(() => isoDate(new Date()))
  const [endDate, setEnd] = useState(startDate)
  const [halfDay, setHalfDay] = useState(false)
  const [extent, setExtent] = useState(100)
  const [note, setNote] = useState('')
  const [done, setDone] = useState<Absence | null>(null)
  const selected = kinds.data?.find((k) => k.code === kind)
  const openEnded = selected?.healthRelated ?? false
  const create = useMutation({
    mutationFn: async (body: Schemas['CreateAbsenceRequest']) => throwIfError(await client.POST('/absences', { body })),
    onSuccess: (a) => {
      setDone(a)
      setNote('')
      void qc.invalidateQueries({ queryKey: absenceKeys.all })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setDone(null)
    create.mutate({
      kind,
      startDate,
      endDate: endDate || null,
      extent: halfDay ? 50 : kind === 'parental' ? extent : 100,
      note,
    })
  }
  return (
    <Card title="Ny frånvaro">
      <form onSubmit={submit} className="grid gap-3 sm:grid-cols-2">
        <Field label="Typ" className="sm:col-span-2">
          <Select value={kind} onChange={(e) => setKind(e.target.value as KindCode)}>
            {kinds.data?.map((k) => (
              <option key={k.code} value={k.code}>
                {k.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="Från och med">
          <Input type="date" required value={startDate} onChange={(e) => setStart(e.target.value)} />
        </Field>
        <Field label="Till och med" help={openEnded ? 'Lämna tomt om du inte vet; friskanmäl dig när du är tillbaka.' : undefined}>
          <Input type="date" required={!openEnded} min={startDate} value={endDate} onChange={(e) => setEnd(e.target.value)} />
        </Field>
        {kind === 'parental' ? (
          <Field label="Omfattning (%)" help="Till exempel 25 för en fjärdedels föräldraledighet.">
            <Input type="number" min={1} max={100} value={extent} onChange={(e) => setExtent(Number(e.target.value))} />
          </Field>
        ) : (
          <label className="flex items-center gap-2 self-end pb-1.5 text-sm">
            <input type="checkbox" checked={halfDay} onChange={(e) => setHalfDay(e.target.checked)} /> Halvdag
          </label>
        )}
        <Field label="Kommentar" className="sm:col-span-2" help={openEnded ? 'Syns bara för dig och HR.' : 'Syns för dig, din chef och HR.'}>
          <Textarea rows={2} value={note} onChange={(e) => setNote(e.target.value)} />
        </Field>
        <div className="flex flex-wrap items-center gap-3 sm:col-span-2">
          <Button type="submit" disabled={create.isPending}>
            {selected?.needsApproval ? 'Skicka ansökan' : 'Anmäl'}
          </Button>
          {done && (
            <span role="status" className="text-sm text-green-700">
              {done.status === 'pending' ? 'Ansökan är skickad till din chef.' : done.status === 'approved' ? 'Frånvaron är registrerad.' : 'Anmälan är registrerad och din chef har fått besked.'}
            </span>
          )}
          <ErrorText error={create.error} />
        </div>
      </form>
    </Card>
  )
}

/** One absence with its actions; used on the person's own page and the approvals page. */
export function AbsenceRow({ absence: a, showPerson = false }: { absence: Absence; showPerson?: boolean }) {
  const client = useApi()
  const qc = useQueryClient()
  const names = useKindNames()
  const path = { params: { path: { absenceId: a.id } } }
  const refresh = () => void qc.invalidateQueries({ queryKey: absenceKeys.all })
  const [ending, setEnding] = useState(false)
  const [endDate, setEndDate] = useState(() => isoDate(new Date()))
  const cancel = useMutation({ mutationFn: async () => throwIfError(await client.POST('/absences/{absenceId}/cancel', path)), onSuccess: refresh })
  const end = useMutation({
    mutationFn: async () => throwIfError(await client.POST('/absences/{absenceId}/end', { ...path, body: { endDate } })),
    onSuccess: () => {
      setEnding(false)
      refresh()
    },
  })
  return (
    <li className="py-3 text-sm">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <span className="min-w-0 flex-1 basis-64">
          {showPerson && <span className="mr-2 font-medium">{a.personName}</span>}
          <span className={showPerson ? '' : 'font-medium'}>{names[a.kind] ?? a.kind}</span>
          <span className="ml-2 text-slate-600">{period(a)}</span>
          <span className="ml-2 text-slate-500">({formatDays(a.days)})</span>
          <span className="ml-2">
            <Badge tone={statusTone[a.status]}>{statusLabel[a.status]}</Badge>
          </span>
          {a.note && <span className="mt-1 block text-slate-500">{a.note}</span>}
          {a.decisionNote && <span className="mt-1 block text-slate-500">Chefens kommentar: {a.decisionNote}</span>}
        </span>
        <span className="flex flex-wrap items-center gap-1">
          {a.canEnd && !ending && (
            <Button variant="secondary" onClick={() => setEnding(true)}>
              Friskanmäl
            </Button>
          )}
          {ending && (
            <>
              <Field label="Sista frånvarodag">
                <Input type="date" min={a.startDate} value={endDate} onChange={(e) => setEndDate(e.target.value)} />
              </Field>
              <Button className="self-end" disabled={end.isPending} onClick={() => end.mutate()}>
                Spara
              </Button>
              <Button className="self-end" variant="ghost" onClick={() => setEnding(false)}>
                Avbryt
              </Button>
            </>
          )}
          {a.canCancel && !ending && (
            <Button variant="danger" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
              Återkalla
            </Button>
          )}
        </span>
      </div>
      <ErrorText error={cancel.error ?? end.error} />
    </li>
  )
}
