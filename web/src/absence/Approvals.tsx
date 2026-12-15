import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Button, Card, Empty, ErrorText, Input, Loading, PageHeader } from '../ui/ui.tsx'
import { absenceKeys, formatDays, period, useKindNames, type Absence } from './shared.ts'

/** Requests waiting for the signed-in manager's (or HR's) decision. */
export function Approvals() {
  const client = useApi()
  const pending = useQuery({ queryKey: absenceKeys.approvals, queryFn: async () => throwIfError(await client.GET('/absence/approvals')) })
  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader title="Attestera ledighet" description="Ansökningar från dina medarbetare som väntar på ditt beslut. Medarbetaren får besked via e-post." />
      <Card>
        {pending.isPending && <Loading />}
        <ErrorText error={pending.error} />
        {pending.data && pending.data.absences.length === 0 && <Empty>Inga ansökningar väntar på dig.</Empty>}
        {pending.data && pending.data.absences.length > 0 && (
          <ul className="-my-2 divide-y divide-slate-200">
            {pending.data.absences.map((a) => (
              <Request key={a.id} absence={a} />
            ))}
          </ul>
        )}
      </Card>
    </div>
  )
}

function Request({ absence: a }: { absence: Absence }) {
  const client = useApi()
  const qc = useQueryClient()
  const names = useKindNames()
  const [note, setNote] = useState('')
  const decide = useMutation({
    mutationFn: async (approve: boolean) =>
      throwIfError(await client.POST('/absences/{absenceId}/decision', { params: { path: { absenceId: a.id } }, body: { approve, note } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: absenceKeys.all }),
  })
  return (
    <li className="py-3 text-sm">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <span className="min-w-0 flex-1 basis-64">
          <span className="font-medium">{a.personName}</span>
          <span className="ml-2">{names[a.kind] ?? a.kind}</span>
          <span className="ml-2 text-slate-600">{period(a)}</span>
          <span className="ml-2 text-slate-500">({formatDays(a.days)})</span>
          {a.note && <span className="mt-1 block text-slate-500">{a.note}</span>}
        </span>
        <Input aria-label={`Kommentar till ${a.personName}`} placeholder="Kommentar (valfri)" value={note} onChange={(e) => setNote(e.target.value)} className="w-48" />
        <Button disabled={decide.isPending} onClick={() => decide.mutate(true)}>
          Godkänn
        </Button>
        <Button variant="secondary" disabled={decide.isPending} onClick={() => decide.mutate(false)}>
          Avslå
        </Button>
      </div>
      <ErrorText error={decide.error} />
    </li>
  )
}
