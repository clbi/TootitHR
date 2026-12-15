import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Card, ErrorText, Loading } from '../ui/ui.tsx'
import { AbsenceRow } from './MyAbsence.tsx'
import { absenceKeys } from './shared.ts'
import { VacationBalanceEditor } from './VacationBalanceEditor.tsx'

/**
 * Absence on the person page, for the person, their managers and HR: the
 * vacation balance (HR edits it) and this year's absences.
 */
export function PersonAbsence({ personId, editable }: { personId: string; editable: boolean }) {
  const client = useApi()
  const [year] = useState(() => new Date().getFullYear())
  const query = { personId, from: `${year}-01-01`, to: `${year}-12-31` }
  const list = useQuery({
    queryKey: absenceKeys.list(query),
    queryFn: async () => throwIfError(await client.GET('/absences', { params: { query } })),
  })
  const active = (list.data?.absences ?? []).filter((a) => a.status !== 'cancelled' && a.status !== 'rejected').reverse()
  return (
    <Card title={`Semester och frånvaro ${year}`} className="md:col-span-2">
      <VacationBalanceEditor personId={personId} year={year} editable={editable} />
      {list.isPending && <Loading />}
      <ErrorText error={list.error} />
      {list.data && (
        <ul className="mt-3 divide-y divide-slate-200 border-t border-slate-200">
          {active.length === 0 && <li className="py-3 text-sm text-slate-500">Ingen frånvaro i år.</li>}
          {active.map((a) => (
            <AbsenceRow key={a.id} absence={a} />
          ))}
        </ul>
      )}
    </Card>
  )
}
