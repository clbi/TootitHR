/** The absence module's cards on the start page (see home.tsx). */
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Card } from '../ui/ui.tsx'
import { absenceKeys, formatDays, useBalance } from './shared.ts'

/** The person's vacation days left this year. Hidden for users who are not in the person register. */
export function MyAbsenceCard() {
  const [year] = useState(() => new Date().getFullYear())
  const b = useBalance(year)
  if (!b.data) return null
  return (
    <Card
      title="Min semester"
      actions={
        <Link to="/absence" className="text-sm text-brand-700 hover:underline">
          Ansök om ledighet
        </Link>
      }
    >
      <p className="text-2xl font-semibold">{formatDays(b.data.remainingDays)}</p>
      <p className="text-sm text-slate-500">
        kvar {year}
        {b.data.pendingDays > 0 && `, varav ${formatDays(b.data.pendingDays)} väntar på attest`}
      </p>
    </Card>
  )
}

/** Requests waiting for the signed-in manager; hidden when there are none. */
export function ApprovalsCard() {
  const client = useApi()
  const pending = useQuery({ queryKey: absenceKeys.approvals, queryFn: async () => throwIfError(await client.GET('/absence/approvals')) })
  const n = pending.data?.absences.length ?? 0
  if (n === 0) return null
  return (
    <Card title="Att attestera">
      <p className="text-sm">
        <Link to="/absence/approvals" className="font-medium text-brand-700 hover:underline">
          {n === 1 ? '1 ledighetsansökan' : `${n} ledighetsansökningar`}
        </Link>{' '}
        väntar på ditt beslut.
      </p>
    </Card>
  )
}
