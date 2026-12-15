import { Link } from '@tanstack/react-router'
import { Mail, Phone, Plus, Upload } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useCurrentUser } from '../lib/api.ts'
import { isHR } from '../nav.ts'
import { Badge, Card, Empty, ErrorText, Input, Loading, PageHeader, Select } from '../ui/ui.tsx'
import { employmentTypes, initials, statusLabels, unitTree, useOrgUnits, usePeople, type Person } from './data.ts'

/** The staff directory: everyone, searchable and filtered by unit. */
export function Directory() {
  const me = useCurrentUser()
  const hr = isHR(me)
  const people = usePeople()
  const units = useOrgUnits()
  const [query, setQuery] = useState('')
  const [unit, setUnit] = useState('')
  const [status, setStatus] = useState<'active' | 'former' | 'all'>('active')

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase()
    return (people.data ?? []).filter((p) => {
      if (status === 'active' && p.status === 'former') return false
      if (status === 'former' && p.status !== 'former') return false
      if (unit && p.orgUnitId !== unit) return false
      if (!q) return true
      return [p.name, p.email, p.title, p.orgUnitName, p.location, p.workPhone].some((v) => v.toLowerCase().includes(q))
    })
  }, [people.data, query, unit, status])

  return (
    <div className="max-w-6xl">
      <PageHeader
        title="Personal"
        description="Alla anställda och konsulter."
        actions={
          hr && (
            <>
              <Link to="/people/import" className="inline-flex items-center gap-1.5 rounded-md border border-slate-300 bg-white px-3.5 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50">
                <Upload className="size-4" aria-hidden />
                Importera
              </Link>
              <Link to="/people/new" className="inline-flex items-center gap-1.5 rounded-md bg-brand-600 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-brand-700">
                <Plus className="size-4" aria-hidden />
                Ny person
              </Link>
            </>
          )
        }
      />
      <div className="mb-4 flex flex-wrap gap-2">
        <Input type="search" placeholder="Sök namn, titel, avdelning…" aria-label="Sök" value={query} onChange={(e) => setQuery(e.target.value)} className="min-w-0 flex-1 basis-64" />
        <Select aria-label="Avdelning" value={unit} onChange={(e) => setUnit(e.target.value)}>
          <option value="">Alla avdelningar</option>
          {unitTree(units.data ?? []).map(({ unit, depth }) => (
            <option key={unit.id} value={unit.id}>
              {' '.repeat(depth * 3) + unit.name}
            </option>
          ))}
        </Select>
        {hr && (
          <Select aria-label="Visa" value={status} onChange={(e) => setStatus(e.target.value as typeof status)}>
            <option value="active">Aktiva och kommande</option>
            <option value="former">Slutat</option>
            <option value="all">Alla</option>
          </Select>
        )}
      </div>
      {people.isPending && <Loading />}
      <ErrorText error={people.error} />
      {people.data && shown.length === 0 && <Empty>Ingen person matchar.</Empty>}
      {shown.length > 0 && (
        <Card className="p-0 sm:p-0">
          <p className="border-b border-slate-200 px-4 py-2 text-xs text-slate-500">{shown.length} personer</p>
          <ul className="divide-y divide-slate-200">
            {shown.map((p) => (
              <PersonRow key={p.id} person={p} />
            ))}
          </ul>
        </Card>
      )}
    </div>
  )
}

function PersonRow({ person: p }: { person: Person }) {
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 text-sm">
      <Avatar name={p.name} />
      <div className="min-w-0 flex-1 basis-48">
        <Link to="/people/$personId" params={{ personId: p.id }} className="font-medium text-slate-900 hover:text-brand-700 hover:underline">
          {p.name}
        </Link>
        <p className="truncate text-slate-500">{[p.title, p.orgUnitName].filter(Boolean).join(' · ') || '–'}</p>
      </div>
      <div className="flex flex-wrap gap-1">
        {p.employmentType === 'consultant' && <Badge>{employmentTypes.consultant}</Badge>}
        {p.status !== 'current' && <Badge tone={p.status === 'upcoming' ? 'green' : 'amber'}>{statusLabels[p.status]}</Badge>}
      </div>
      <div className="flex basis-full flex-wrap gap-x-4 text-slate-600 sm:basis-auto">
        <a href={`mailto:${p.email}`} className="inline-flex items-center gap-1 hover:text-brand-700">
          <Mail className="size-3.5" aria-hidden />
          {p.email}
        </a>
        {p.workPhone && (
          <a href={`tel:${p.workPhone.replace(/\s/g, '')}`} className="inline-flex items-center gap-1 hover:text-brand-700">
            <Phone className="size-3.5" aria-hidden />
            {p.workPhone}
          </a>
        )}
      </div>
    </li>
  )
}

export function Avatar({ name, size = 'md' }: { name: string; size?: 'md' | 'lg' }) {
  return (
    <span
      aria-hidden
      className={
        size === 'lg'
          ? 'inline-flex size-14 shrink-0 items-center justify-center rounded-full bg-brand-100 text-lg font-semibold text-brand-700'
          : 'inline-flex size-9 shrink-0 items-center justify-center rounded-full bg-brand-100 text-xs font-semibold text-brand-700'
      }
    >
      {initials(name)}
    </span>
  )
}
