/** The reports module's cards on the start page (see home.tsx). */
import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { formatDate } from '../lib/format.ts'
import { Card, ErrorText } from '../ui/ui.tsx'
import { formatNumber, useAbsenceReport, useHeadcount, useNewColleagues } from './api.ts'

/** Who started recently or starts soon. Everyone sees it. */
export function NewColleaguesCard() {
  const people = useNewColleagues()
  const [today] = useState(() => new Date().toLocaleDateString('sv-SE'))
  if (people.isPending) return null
  if (people.error) return <Card title="Nya kollegor"><ErrorText error={people.error} /></Card>
  return (
    <Card title="Nya kollegor">
      {people.data.length === 0 ? (
        <p className="text-sm text-slate-500">Ingen har börjat den senaste månaden.</p>
      ) : (
        <ul className="space-y-2 text-sm">
          {people.data.map((p) => (
            <li key={p.personId} className="flex items-baseline justify-between gap-3">
              <span className="min-w-0">
                <span className="font-medium">{p.name}</span>
                {(p.title || p.unit) && <span className="block truncate text-xs text-slate-500">{[p.title, p.unit].filter(Boolean).join(', ')}</span>}
              </span>
              <span className="shrink-0 text-xs text-slate-500">
                {p.date > today ? 'börjar ' : 'började '}
                {formatDate(p.date)}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

/** Head count at a glance, for HR (the company) and managers (their team). */
export function HeadcountCard() {
  const h = useHeadcount()
  if (h.isPending || h.data === null) return null
  if (h.error) return <Card title="Personal"><ErrorText error={h.error} /></Card>
  const d = h.data
  return (
    <Card
      title={d.scope === 'company' ? 'Personal' : 'Mitt team'}
      actions={
        <Link to="/reports" className="text-sm text-brand-700 hover:underline">
          Rapporter
        </Link>
      }
    >
      <dl className="grid grid-cols-3 gap-2 text-center">
        <Stat label="Totalt" value={d.total} />
        <Stat label="Anställda" value={d.employees} />
        <Stat label="Konsulter" value={d.consultants} />
      </dl>
      {(d.upcomingStarts.length > 0 || d.upcomingEnds.length > 0) && (
        <p className="mt-3 text-xs text-slate-500">
          Närmaste 30 dagarna: {d.upcomingStarts.length} börjar, {d.upcomingEnds.length} slutar.
        </p>
      )}
    </Card>
  )
}

/** Absence at a glance, for HR (the company) and managers (their team). */
export function AbsenceCard() {
  const a = useAbsenceReport()
  if (a.isPending || a.data === null) return null
  if (a.error) return <Card title="Frånvaro"><ErrorText error={a.error} /></Card>
  const d = a.data
  return (
    <Card
      title="Frånvaro"
      actions={
        <Link to="/reports" className="text-sm text-brand-700 hover:underline">
          Rapporter
        </Link>
      }
    >
      <dl className="grid grid-cols-3 gap-2 text-center">
        <Stat label="Borta i dag" value={d.absentToday} />
        <Stat label="Sjukfrånvaro i år" value={formatNumber(d.sickPercent, ' %')} />
        <Stat label="Att följa upp" value={d.followUp.length} />
      </dl>
    </Card>
  )
}

export function Stat({ label, value }: { label: string; value: string | number }) {
  return (
    <div className="rounded-md bg-slate-50 px-2 py-3">
      <dd className="text-2xl font-semibold tabular-nums">{value}</dd>
      <dt className="text-xs text-slate-500">{label}</dt>
    </div>
  )
}
