import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Button, ErrorText, Field, Input, Loading } from '../ui/ui.tsx'
import { absenceKeys, formatDays, useBalance } from './shared.ts'

/**
 * A person's vacation balance for a year, with a form where HR sets the
 * entitlement and carried-over days. Meant for the person page; shows the
 * form only when `editable`.
 */
export function VacationBalanceEditor({ personId, year, editable }: { personId: string; year: number; editable: boolean }) {
  const balance = useBalance(year, personId)
  if (balance.isPending) return <Loading />
  if (!balance.data) return <ErrorText error={balance.error} />
  const b = balance.data
  return (
    <div className="space-y-3 text-sm">
      <p>
        Kvar: <strong>{formatDays(b.remainingDays)}</strong> (godkänd semester {formatDays(b.usedDays)}
        {b.pendingDays > 0 && `, väntar på attest ${formatDays(b.pendingDays)}`})
      </p>
      {editable && <BalanceForm key={`${b.entitledDays}/${b.carriedDays}`} personId={personId} year={year} entitledDays={b.entitledDays} carriedDays={b.carriedDays} />}
    </div>
  )
}

function BalanceForm(props: { personId: string; year: number; entitledDays: number; carriedDays: number }) {
  const { personId, year } = props
  const client = useApi()
  const qc = useQueryClient()
  const [entitled, setEntitled] = useState(String(props.entitledDays))
  const [carried, setCarried] = useState(String(props.carriedDays))
  const save = useMutation({
    mutationFn: async () =>
      throwIfError(
        await client.PUT('/absence/balance/{personId}/{year}', {
          params: { path: { personId, year } },
          body: { entitledDays: Number(entitled), carriedDays: Number(carried) },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: absenceKeys.all }),
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }
  return (
    <form onSubmit={submit} className="flex flex-wrap items-end gap-3">
      <Field label="Semesterdagar per år">
        <Input type="number" min={0} max={100} value={entitled} onChange={(e) => setEntitled(e.target.value)} className="w-24" />
      </Field>
      <Field label="Sparade dagar">
        <Input type="number" min={0} max={200} value={carried} onChange={(e) => setCarried(e.target.value)} className="w-24" />
      </Field>
      <Button type="submit" disabled={save.isPending}>
        Spara
      </Button>
      <ErrorText error={save.error} />
    </form>
  )
}
