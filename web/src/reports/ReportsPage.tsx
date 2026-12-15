/** Staff statistics and exports. HR sees the company, managers their team. */
import { useState } from 'react'
import { useCurrentUser } from '../lib/api.ts'
import { formatDate } from '../lib/format.ts'
import { isHR } from '../nav.ts'
import { Card, Empty, ErrorText, Field, Input, Loading, PageHeader, Select, fieldClass } from '../ui/ui.tsx'
import { monthOf, staffExportUrl, useHeadcount, type Headcount, type StaffChange } from './api.ts'
import { Stat } from './HomeCards.tsx'

export function ReportsPage() {
  const me = useCurrentUser()
  const [date, setDate] = useState('')
  const h = useHeadcount(date || undefined)
  return (
    <div className="max-w-5xl space-y-6">
      <PageHeader
        title="Rapporter"
        description={h.data?.scope === 'team' ? 'Statistik för dem som rapporterar till dig, direkt eller längre ner.' : 'Personalstatistik och export till lön.'}
        actions={
          <label className="flex items-center gap-2 text-sm text-slate-600">
            Per dag
            <Input type="date" value={date} onChange={(e) => setDate(e.target.value)} aria-label="Per dag" />
          </label>
        }
      />
      {h.isPending && <Loading />}
      <ErrorText error={h.error} />
      {h.data === null && <Empty>Rapporterna är till för HR och chefer.</Empty>}
      {h.data && <Statistics h={h.data} />}
      {isHR(me) && <StaffExport />}
    </div>
  )
}

function Statistics({ h }: { h: Headcount }) {
  return (
    <>
      <Card title={`Personal ${formatDate(h.asOf)}`}>
        <dl className="grid grid-cols-2 gap-2 text-center sm:grid-cols-3 lg:grid-cols-6">
          <Stat label="Totalt" value={h.total} />
          <Stat label="Anställda" value={h.employees} />
          <Stat label="Konsulter" value={h.consultants} />
          <Stat label="Började, 12 mån" value={h.joined12m} />
          <Stat label="Slutade, 12 mån" value={h.left12m} />
          <Stat label="Personalomsättning" value={h.turnoverPercent == null ? '–' : `${h.turnoverPercent.toLocaleString('sv-SE')} %`} />
        </dl>
        <p className="mt-3 text-xs text-slate-500">
          Personalomsättning: anställda (inte konsulter) som slutat de senaste tolv månaderna, delat med genomsnittligt antal anställda.
        </p>
      </Card>
      <div className="grid items-start gap-4 md:grid-cols-2">
        <Breakdown title="Per anställningsform" rows={h.byEmploymentType} total={h.total} />
        <Breakdown title="Per avdelning" rows={h.byUnit} total={h.total} />
        <Changes title="Börjar inom 30 dagar" rows={h.upcomingStarts} empty="Ingen börjar de närmaste 30 dagarna." />
        <Changes title="Slutar inom 30 dagar" rows={h.upcomingEnds} empty="Ingen slutar de närmaste 30 dagarna." />
      </div>
    </>
  )
}

function Breakdown({ title, rows, total }: { title: string; rows: Headcount['byUnit']; total: number }) {
  return (
    <Card title={title}>
      {rows.length === 0 ? (
        <p className="text-sm text-slate-500">Ingen personal den dagen.</p>
      ) : (
        <ul className="space-y-2 text-sm">
          {rows.map((r) => (
            <li key={r.key}>
              <div className="flex justify-between gap-3">
                <span className="truncate">{r.label}</span>
                <span className="tabular-nums text-slate-600">{r.count}</span>
              </div>
              <div className="mt-1 h-1.5 rounded-full bg-slate-100" aria-hidden>
                <div className="h-1.5 rounded-full bg-brand-500" style={{ width: `${total ? (r.count / total) * 100 : 0}%` }} />
              </div>
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

function Changes({ title, rows, empty }: { title: string; rows: StaffChange[]; empty: string }) {
  return (
    <Card title={title}>
      {rows.length === 0 ? (
        <p className="text-sm text-slate-500">{empty}</p>
      ) : (
        <ul className="divide-y divide-slate-100 text-sm">
          {rows.map((p) => (
            <li key={p.personId} className="flex items-baseline justify-between gap-3 py-1.5">
              <span className="min-w-0">
                <span className="font-medium">{p.name}</span>
                {(p.title || p.unit) && <span className="block truncate text-xs text-slate-500">{[p.title, p.unit].filter(Boolean).join(', ')}</span>}
              </span>
              <span className="shrink-0 text-xs text-slate-500">{formatDate(p.date)}</span>
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

function StaffExport() {
  const [month, setMonth] = useState(() => monthOf(new Date()))
  const [format, setFormat] = useState<'xlsx' | 'csv'>('xlsx')
  const [consultants, setConsultants] = useState(false)
  return (
    <Card title="Personallista till lön">
      <p className="mb-4 text-sm text-slate-600">
        Alla som arbetar någon dag under månaden, med anställningsform, avdelning, chef, start- och slutdatum och vilka som börjar eller slutar. Varje export skrivs
        till granskningsloggen.
      </p>
      <div className="flex flex-wrap items-end gap-4">
        <Field label="Månad">
          <Input type="month" value={month} onChange={(e) => setMonth(e.target.value)} required />
        </Field>
        <Field label="Format">
          <Select value={format} onChange={(e) => setFormat(e.target.value as 'xlsx' | 'csv')}>
            <option value="xlsx">Excel (.xlsx)</option>
            <option value="csv">CSV (semikolon)</option>
          </Select>
        </Field>
        <label className="flex items-center gap-2 pb-2 text-sm">
          <input type="checkbox" checked={consultants} onChange={(e) => setConsultants(e.target.checked)} />
          Ta med konsulter
        </label>
        <a
          href={month ? staffExportUrl(month, format, consultants) : undefined}
          download
          aria-disabled={!month}
          className={`${fieldClass} !border-brand-600 !bg-brand-600 font-medium !text-white hover:!bg-brand-700`}
        >
          Ladda ner
        </a>
      </div>
    </Card>
  )
}
