/** Staff statistics and exports. HR sees the company, managers their team. */
import { useState } from 'react'
import { useCurrentUser } from '../lib/api.ts'
import { formatDate } from '../lib/format.ts'
import { isHR } from '../nav.ts'
import { Card, Empty, ErrorText, Field, Input, Loading, PageHeader, Select, fieldClass } from '../ui/ui.tsx'
import { exportUrl, formatNumber, monthOf, useAbsenceReport, useHeadcount, type AbsenceReport, type Headcount, type StaffChange } from './api.ts'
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
      {h.data && <AbsenceSection />}
      {isHR(me) && <PayrollExport />}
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

/** Periods to pick for the absence report, as [label, from, to]. */
function periods(today: Date): [string, string, string][] {
  const iso = (d: Date) => d.toLocaleDateString('sv-SE')
  const y = today.getFullYear()
  const m = today.getMonth()
  return [
    ['I år', `${y}-01-01`, iso(today)],
    ['Denna månad', iso(new Date(y, m, 1)), iso(today)],
    ['Förra månaden', iso(new Date(y, m - 1, 1)), iso(new Date(y, m, 0))],
    ['Senaste 12 månaderna', iso(new Date(y, m - 12, today.getDate() + 1)), iso(today)],
    ['Förra året', `${y - 1}-01-01`, `${y - 1}-12-31`],
  ]
}

function AbsenceSection() {
  const [options] = useState(() => periods(new Date()))
  const [period, setPeriod] = useState(0)
  const [, from, to] = options[period]
  const a = useAbsenceReport(from, to)
  return (
    <section aria-label="Frånvaro" className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <h2 className="flex-1 text-lg font-semibold">Frånvaro</h2>
        <Select value={period} onChange={(e) => setPeriod(Number(e.target.value))} aria-label="Period">
          {options.map(([label], i) => (
            <option key={label} value={i}>
              {label}
            </option>
          ))}
        </Select>
      </div>
      {a.isPending && <Loading />}
      <ErrorText error={a.error} />
      {a.data && <AbsenceStatistics a={a.data} />}
    </section>
  )
}

function AbsenceStatistics({ a }: { a: AbsenceReport }) {
  return (
    <>
      <Card title={`${formatDate(a.from)} – ${formatDate(a.to)}`}>
        <dl className="grid grid-cols-2 gap-2 text-center sm:grid-cols-4">
          <Stat label="Sjukfrånvaro" value={formatNumber(a.sickPercent, ' %')} />
          <Stat label="Borta i dag" value={a.absentToday} />
          <Stat label="Arbetsdagar i perioden" value={a.workDays} />
          <Stat label="Att följa upp" value={a.followUp.length} />
        </dl>
        <p className="mt-3 text-xs text-slate-500">
          Sjukfrånvaro: anställdas sjukdagar (inte VAB, inte konsulter) delat med de arbetsdagar de var anställda. Dagar är arbetsdagar, halvdagar räknas som en halv.
        </p>
      </Card>
      <div className="grid items-start gap-4 md:grid-cols-2">
        <Card title="Per frånvarotyp">
          {a.byKind.length === 0 ? (
            <p className="text-sm text-slate-500">Ingen frånvaro i perioden.</p>
          ) : (
            <table className="w-full text-left text-sm">
              <thead className="text-xs text-slate-500">
                <tr>
                  <th className="py-1 font-medium">Typ</th>
                  <th className="py-1 text-right font-medium">Dagar</th>
                  <th className="py-1 text-right font-medium">Personer</th>
                  <th className="py-1 text-right font-medium">Tillfällen</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 tabular-nums">
                {a.byKind.map((k) => (
                  <tr key={k.kind}>
                    <td className="py-1.5">{k.label}</td>
                    <td className="py-1.5 text-right">{formatNumber(k.days)}</td>
                    <td className="py-1.5 text-right">{k.people}</td>
                    <td className="py-1.5 text-right">{k.periods}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>
        <Card title="Sjukfrånvaro per avdelning">
          {a.sickByUnit.length === 0 ? (
            <p className="text-sm text-slate-500">Inga anställda i perioden.</p>
          ) : (
            <table className="w-full text-left text-sm">
              <thead className="text-xs text-slate-500">
                <tr>
                  <th className="py-1 font-medium">Avdelning</th>
                  <th className="py-1 text-right font-medium">Anställda</th>
                  <th className="py-1 text-right font-medium">Sjukdagar</th>
                  <th className="py-1 text-right font-medium">Andel</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 tabular-nums">
                {a.sickByUnit.map((u) => (
                  <tr key={u.key}>
                    <td className="py-1.5">{u.label}</td>
                    <td className="py-1.5 text-right">{u.employees}</td>
                    <td className="py-1.5 text-right">{formatNumber(u.sickDays)}</td>
                    <td className="py-1.5 text-right">{formatNumber(u.sickPercent, ' %')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>
      </div>
      <Card title="Att följa upp">
        <p className="mb-3 text-xs text-slate-500">
          Sex eller fler sjukperioder de senaste tolv månaderna, eller en pågående sjukskrivning på minst 15 dagar. Underlag för rehabiliteringssamtal.
        </p>
        {a.followUp.length === 0 ? (
          <p className="text-sm text-slate-500">Ingen att följa upp.</p>
        ) : (
          <ul className="divide-y divide-slate-100 text-sm">
            {a.followUp.map((f) => (
              <li key={f.personId} className="flex items-baseline justify-between gap-3 py-1.5">
                <span className="min-w-0">
                  <span className="font-medium">{f.name}</span>
                  {f.unit && <span className="block truncate text-xs text-slate-500">{f.unit}</span>}
                </span>
                <span className="shrink-0 text-xs text-slate-500">
                  {f.periods} sjukperioder
                  {f.ongoingSince && `, sjuk sedan ${formatDate(f.ongoingSince)}`}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Card>
    </>
  )
}

function PayrollExport() {
  const [month, setMonth] = useState(() => monthOf(new Date()))
  const [format, setFormat] = useState<'xlsx' | 'csv'>('xlsx')
  const [consultants, setConsultants] = useState(false)
  const link = `${fieldClass} !border-brand-600 !bg-brand-600 font-medium !text-white hover:!bg-brand-700`
  return (
    <Card title="Export till lön">
      <p className="mb-4 text-sm text-slate-600">
        <strong>Personallista</strong>: alla som arbetar någon dag under månaden, med anställnings- och personnummer, anställningsform, avdelning, chef, vilka som börjar
        eller slutar och frånvarodagar per typ. <strong>Frånvarolista</strong>: en rad per frånvaro under månaden med datum, omfattning och dagar, utan anteckningar.
        Varje export skrivs till granskningsloggen.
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
        <a href={month ? exportUrl('staff', month, format, consultants) : undefined} download aria-disabled={!month} className={link}>
          Personallista
        </a>
        <a href={month ? exportUrl('absence', month, format, consultants) : undefined} download aria-disabled={!month} className={link}>
          Frånvarolista
        </a>
      </div>
    </Card>
  )
}
