import { useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { useState } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi, useCurrentUser } from '../lib/api.ts'
import { isHR } from '../nav.ts'
import { Button, Card, Empty, ErrorText, Loading, PageHeader } from '../ui/ui.tsx'
import { absenceKeys, isoDate, kindColor, period, statusLabel, useHolidays, useKindNames, useKinds, type Absence } from './shared.ts'

const monthName = (d: Date) => d.toLocaleDateString('sv-SE', { month: 'long', year: 'numeric' })

/**
 * Who is away, a month at a time: the signed-in person and everyone below
 * them in the reporting line, or everyone for HR.
 */
export function Calendar() {
  const me = useCurrentUser()
  const client = useApi()
  const names = useKindNames()
  const kinds = useKinds()
  const [month, setMonth] = useState(() => {
    const d = new Date()
    return new Date(d.getFullYear(), d.getMonth(), 1)
  })
  const [everyone, setEveryone] = useState(false)
  const last = new Date(month.getFullYear(), month.getMonth() + 1, 0)
  const days = Array.from({ length: last.getDate() }, (_, i) => new Date(month.getFullYear(), month.getMonth(), i + 1))
  const query = { scope: everyone ? 'all' : 'team', from: isoDate(month), to: isoDate(last), status: 'pending,approved,reported' } as const
  const list = useQuery({
    queryKey: absenceKeys.list(query),
    queryFn: async () => throwIfError(await client.GET('/absences', { params: { query } })),
  })
  const holidays = useHolidays(month.getFullYear())
  const holidayName = new Map((holidays.data ?? []).map((h) => [h.date, h.name]))
  const [today] = useState(() => isoDate(new Date()))

  const rows = new Map<string, { name: string; absences: Absence[] }>()
  for (const a of list.data?.absences ?? []) {
    const row = rows.get(a.personId) ?? { name: a.personName, absences: [] }
    row.absences.push(a)
    rows.set(a.personId, row)
  }
  const people = [...rows.entries()].sort((a, b) => a[1].name.localeCompare(b[1].name, 'sv'))
  const on = (a: Absence, day: string) => a.startDate <= day && (a.endDate ? a.endDate >= day : day <= today)
  const step = (n: number) => setMonth(new Date(month.getFullYear(), month.getMonth() + n, 1))

  return (
    <div className="space-y-6">
      <PageHeader
        title="Frånvarokalender"
        description={everyone ? 'All frånvaro i bolaget.' : 'Din och dina medarbetares frånvaro.'}
        actions={
          isHR(me) && (
            <Button variant="secondary" onClick={() => setEveryone(!everyone)}>
              {everyone ? 'Visa mitt team' : 'Visa alla'}
            </Button>
          )
        }
      />
      <Card>
        <div className="mb-4 flex items-center gap-2">
          <Button variant="ghost" aria-label="Föregående månad" onClick={() => step(-1)}>
            <ChevronLeft className="size-4" aria-hidden />
          </Button>
          <h2 className="w-40 text-center font-semibold capitalize">{monthName(month)}</h2>
          <Button variant="ghost" aria-label="Nästa månad" onClick={() => step(1)}>
            <ChevronRight className="size-4" aria-hidden />
          </Button>
        </div>
        {list.isPending && <Loading />}
        <ErrorText error={list.error} />
        {list.data && people.length === 0 && <Empty>Ingen frånvaro den här månaden.</Empty>}
        {people.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full border-separate border-spacing-0 text-xs">
              <thead>
                <tr>
                  <th className="sticky left-0 bg-white pr-3 text-left font-medium text-slate-500">Person</th>
                  {days.map((d) => {
                    const iso = isoDate(d)
                    const off = d.getDay() === 0 || d.getDay() === 6 || holidayName.has(iso)
                    return (
                      <th key={iso} title={holidayName.get(iso)} className={clsx('min-w-6 px-0.5 text-center font-normal', off ? 'text-slate-400' : 'text-slate-600', iso === today && 'font-bold text-brand-700')}>
                        {d.getDate()}
                      </th>
                    )
                  })}
                </tr>
              </thead>
              <tbody>
                {people.map(([id, row]) => (
                  <tr key={id}>
                    <th scope="row" className="sticky left-0 bg-white py-1 pr-3 text-left font-medium whitespace-nowrap">
                      {row.name}
                    </th>
                    {days.map((d) => {
                      const iso = isoDate(d)
                      const off = d.getDay() === 0 || d.getDay() === 6 || holidayName.has(iso)
                      const a = row.absences.find((x) => on(x, iso))
                      return (
                        <td key={iso} className={clsx('h-7 border-l border-white p-0', off && 'bg-slate-100')}>
                          {a && !off && (
                            <span
                              title={`${row.name}: ${names[a.kind] ?? a.kind} ${period(a)} (${statusLabel[a.status]})`}
                              className={clsx('block h-5 rounded-sm', kindColor[a.kind], a.status === 'pending' && 'opacity-40', a.extent < 100 && 'h-2.5')}
                            />
                          )}
                        </td>
                      )
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <ul className="mt-4 flex flex-wrap gap-x-4 gap-y-1 text-xs text-slate-600" aria-label="Färger">
          {kinds.data?.map((k) => (
            <li key={k.code} className="flex items-center gap-1.5">
              <span className={clsx('inline-block size-3 rounded-sm', kindColor[k.code])} /> {k.name}
            </li>
          ))}
          <li className="flex items-center gap-1.5">
            <span className="inline-block size-3 rounded-sm bg-slate-400 opacity-40" /> Väntar på attest
          </li>
        </ul>
      </Card>
    </div>
  )
}
