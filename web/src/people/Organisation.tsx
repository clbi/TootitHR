import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ChevronDown, ChevronRight, Users } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { errorMessage, useApi, useCurrentUser } from '../lib/api.ts'
import { isHR } from '../nav.ts'
import { Button, Card, Empty, ErrorText, Field, Input, Loading, PageHeader, Select } from '../ui/ui.tsx'
import { Avatar } from './Directory.tsx'
import { peopleKeys, unitTree, useOrgUnits, usePeople, type OrgUnit, type Person } from './data.ts'

/** The organisation: units as a tree with their heads and people. HR manages the units here. */
export function Organisation() {
  const me = useCurrentUser()
  const hr = isHR(me)
  const units = useOrgUnits()
  const people = usePeople()
  const [open, setOpen] = useState<Set<string>>(new Set())
  const toggle = (id: string) =>
    setOpen((s) => {
      const n = new Set(s)
      if (n.has(id)) n.delete(id)
      else n.add(id)
      return n
    })
  const current = (people.data ?? []).filter((p) => p.status !== 'former')
  const tree = unitTree(units.data ?? [])
  const unplaced = current.filter((p) => !p.orgUnitId)

  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader title="Organisation" description="Avdelningar och team, med chef och medarbetare." />
      {hr && <NewUnit units={units.data ?? []} />}
      {(units.isPending || people.isPending) && <Loading />}
      <ErrorText error={units.error ?? people.error} />
      {units.data && tree.length === 0 && <Empty>Inga avdelningar än.{hr && ' Lägg till den första ovan.'}</Empty>}
      {tree.length > 0 && (
        <Card className="p-0 sm:p-0">
          <ul className="divide-y divide-slate-200">
            {tree.map(({ unit, depth }) => (
              <UnitRow
                key={unit.id}
                unit={unit}
                depth={depth}
                open={open.has(unit.id)}
                onToggle={() => toggle(unit.id)}
                members={current.filter((p) => p.orgUnitId === unit.id)}
                units={units.data ?? []}
                people={current}
                hr={hr}
              />
            ))}
          </ul>
        </Card>
      )}
      {unplaced.length > 0 && tree.length > 0 && (
        <Card title={`Utan avdelning (${unplaced.length})`}>
          <Members members={unplaced} />
        </Card>
      )}
    </div>
  )
}

function UnitRow({
  unit,
  depth,
  open,
  onToggle,
  members,
  units,
  people,
  hr,
}: {
  unit: OrgUnit
  depth: number
  open: boolean
  onToggle: () => void
  members: Person[]
  units: OrgUnit[]
  people: Person[]
  hr: boolean
}) {
  const [editing, setEditing] = useState(false)
  const Chevron = open ? ChevronDown : ChevronRight
  return (
    <li className="px-4 py-2.5 text-sm" style={{ paddingLeft: `${1 + depth * 1.5}rem` }}>
      <div className="flex flex-wrap items-center gap-2">
        <button onClick={onToggle} className="flex min-w-0 flex-1 items-center gap-1.5 text-left" aria-expanded={open}>
          <Chevron className="size-4 shrink-0 text-slate-400" aria-hidden />
          <span className="font-medium">{unit.name}</span>
          <span className="inline-flex items-center gap-0.5 text-xs text-slate-500" title="Personer i avdelningen">
            <Users className="size-3.5" aria-hidden />
            {unit.peopleCount}
          </span>
          {unit.headName && <span className="truncate text-slate-500">· Chef: {unit.headName}</span>}
        </button>
        {hr && !editing && (
          <Button variant="ghost" onClick={() => setEditing(true)}>
            Ändra
          </Button>
        )}
      </div>
      {editing && <EditUnit unit={unit} units={units} people={people} onDone={() => setEditing(false)} />}
      {open && (
        <div className="mt-2 pl-6">
          {members.length ? <Members members={members} headId={unit.headId} /> : <p className="text-slate-500">Inga personer direkt i avdelningen.</p>}
        </div>
      )}
    </li>
  )
}

function Members({ members, headId }: { members: Person[]; headId?: string | null }) {
  const sorted = [...members].sort((a, b) => Number(b.id === headId) - Number(a.id === headId))
  return (
    <ul className="grid gap-2 sm:grid-cols-2">
      {sorted.map((p) => (
        <li key={p.id} className="flex items-center gap-2">
          <Avatar name={p.name} />
          <span className="min-w-0">
            <Link to="/people/$personId" params={{ personId: p.id }} className="font-medium hover:text-brand-700 hover:underline">
              {p.name}
            </Link>
            <span className="block truncate text-slate-500">{p.id === headId ? `Chef${p.title ? ' · ' + p.title : ''}` : p.title}</span>
          </span>
        </li>
      ))}
    </ul>
  )
}

function useRefresh() {
  const qc = useQueryClient()
  return () => {
    void qc.invalidateQueries({ queryKey: peopleKeys.units })
    void qc.invalidateQueries({ queryKey: peopleKeys.all })
  }
}

function NewUnit({ units }: { units: OrgUnit[] }) {
  const client = useApi()
  const refresh = useRefresh()
  const [name, setName] = useState('')
  const [parentId, setParent] = useState('')
  const create = useMutation({
    mutationFn: async (body: Schemas['OrgUnitInput']) => throwIfError(await client.POST('/org-units', { body })),
    onSuccess: () => {
      setName('')
      refresh()
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    create.mutate({ name: name.trim(), parentId: parentId || undefined })
  }
  return (
    <Card title="Ny avdelning">
      <form onSubmit={submit} className="flex flex-wrap items-end gap-3">
        <Field label="Namn" className="w-full sm:w-64">
          <Input required value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Ligger under" className="w-full sm:w-64">
          <UnitSelect units={units} value={parentId} onChange={setParent} />
        </Field>
        <Button type="submit" disabled={create.isPending}>
          Lägg till
        </Button>
      </form>
      <div className="mt-2">
        <ErrorText error={create.error} />
      </div>
    </Card>
  )
}

function UnitSelect({ units, value, onChange, exclude }: { units: OrgUnit[]; value: string; onChange: (v: string) => void; exclude?: string }) {
  return (
    <Select value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">Högsta nivån</option>
      {unitTree(units)
        .filter(({ unit }) => unit.id !== exclude)
        .map(({ unit, depth }) => (
          <option key={unit.id} value={unit.id}>
            {' '.repeat(depth * 3) + unit.name}
          </option>
        ))}
    </Select>
  )
}

function EditUnit({ unit, units, people, onDone }: { unit: OrgUnit; units: OrgUnit[]; people: Person[]; onDone: () => void }) {
  const client = useApi()
  const refresh = useRefresh()
  const [name, setName] = useState(unit.name)
  const [parentId, setParent] = useState(unit.parentId ?? '')
  const [headId, setHead] = useState(unit.headId ?? '')
  const path = { params: { path: { unitId: unit.id } } }
  const save = useMutation({
    mutationFn: async (body: Schemas['OrgUnitInput']) => throwIfError(await client.PATCH('/org-units/{unitId}', { ...path, body })),
    onSuccess: () => {
      refresh()
      onDone()
    },
  })
  const remove = useMutation({
    mutationFn: async () => {
      const res = await client.DELETE('/org-units/{unitId}', path)
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: () => {
      refresh()
      onDone()
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate({ name: name.trim(), parentId, headId })
  }
  return (
    <form onSubmit={submit} className="mt-2 flex flex-wrap items-end gap-3 rounded-md bg-slate-50 p-3">
      <Field label="Namn" className="w-full sm:w-52">
        <Input required value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="Ligger under" className="w-full sm:w-52">
        <UnitSelect units={units} value={parentId} onChange={setParent} exclude={unit.id} />
      </Field>
      <Field label="Chef" className="w-full sm:w-52">
        <Select value={headId} onChange={(e) => setHead(e.target.value)}>
          <option value="">Ingen</option>
          {people.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </Select>
      </Field>
      <div className="flex gap-1">
        <Button type="submit" disabled={save.isPending}>
          Spara
        </Button>
        <Button variant="secondary" onClick={onDone}>
          Avbryt
        </Button>
        <Button variant="danger" disabled={remove.isPending} onClick={() => remove.mutate()}>
          Ta bort
        </Button>
      </div>
      {(save.error || remove.error) && <p className="w-full text-sm text-red-600">{errorMessage(save.error ?? remove.error)}</p>}
    </form>
  )
}
