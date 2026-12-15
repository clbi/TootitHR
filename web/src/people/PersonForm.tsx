import { useState, type FormEvent } from 'react'
import { ApiError } from '../api/client.ts'
import { Button, Card, ErrorText, Field, Input, Select, Textarea } from '../ui/ui.tsx'
import { employmentTypes, unitTree, useOrgUnits, usePeople, type Person, type PersonInput } from './data.ts'

type Key = keyof PersonInput & string
type Values = Record<Key, string>

type FieldDef = { key: Key; label: string; type?: 'text' | 'email' | 'date' | 'tel' | 'textarea' | 'employment' | 'unit' | 'manager'; self?: boolean; help?: string; wide?: boolean }

const groups: { title: string; note?: string; fields: FieldDef[] }[] = [
  {
    title: 'Person och kontakt',
    fields: [
      { key: 'firstName', label: 'Förnamn' },
      { key: 'lastName', label: 'Efternamn' },
      { key: 'email', label: 'E-post (arbete)', type: 'email' },
      { key: 'workPhone', label: 'Telefon (arbete)', type: 'tel', self: true },
      { key: 'title', label: 'Befattning' },
      { key: 'location', label: 'Kontor/ort' },
    ],
  },
  {
    title: 'Anställning',
    fields: [
      { key: 'employmentType', label: 'Anställningsform', type: 'employment' },
      { key: 'employeeNumber', label: 'Anställningsnummer' },
      { key: 'orgUnitId', label: 'Avdelning', type: 'unit' },
      { key: 'managerId', label: 'Chef', type: 'manager' },
      { key: 'startDate', label: 'Startdatum', type: 'date' },
      { key: 'endDate', label: 'Slutdatum', type: 'date' },
      { key: 'company', label: 'Konsultbolag', help: 'För konsulter' },
      { key: 'emergencyContact', label: 'Anhörig att kontakta', self: true, help: 'Namn och telefonnummer' },
    ],
  },
  {
    title: 'Personuppgifter',
    note: 'Känsliga uppgifter. Syns bara för personen själv och HR.',
    fields: [
      { key: 'personalNumber', label: 'Personnummer', help: 'ÅÅÅÅMMDD-NNNN' },
      { key: 'birthDate', label: 'Födelsedatum', type: 'date', help: 'Fylls i från personnumret' },
      { key: 'privateEmail', label: 'Privat e-post', type: 'email', self: true },
      { key: 'privatePhone', label: 'Privat telefon', type: 'tel', self: true },
      { key: 'streetAddress', label: 'Gatuadress', self: true },
      { key: 'postalCode', label: 'Postnummer', self: true },
      { key: 'city', label: 'Ort', self: true },
      { key: 'bankAccount', label: 'Bankkonto (för lön)', self: true, help: 'Clearingnummer och kontonummer' },
    ],
  },
  {
    title: 'HR',
    note: 'Syns bara för HR.',
    fields: [{ key: 'hrNotes', label: 'Anteckningar', type: 'textarea', wide: true }],
  },
]

/** The form's values for a person, or empty values for a new one. */
function valuesOf(p?: Person): Values {
  return {
    email: p?.email ?? '',
    firstName: p?.firstName ?? '',
    lastName: p?.lastName ?? '',
    title: p?.title ?? '',
    employmentType: p?.employmentType ?? 'permanent',
    orgUnitId: p?.orgUnitId ?? '',
    managerId: p?.managerId ?? '',
    workPhone: p?.workPhone ?? '',
    location: p?.location ?? '',
    startDate: p?.employment?.startDate ?? '',
    endDate: p?.employment?.endDate ?? '',
    employeeNumber: p?.employment?.employeeNumber ?? '',
    company: p?.employment?.company ?? '',
    emergencyContact: p?.employment?.emergencyContact ?? '',
    personalNumber: p?.private?.personalNumber ?? '',
    birthDate: p?.private?.birthDate ?? '',
    privateEmail: p?.private?.privateEmail ?? '',
    privatePhone: p?.private?.privatePhone ?? '',
    streetAddress: p?.private?.streetAddress ?? '',
    postalCode: p?.private?.postalCode ?? '',
    city: p?.private?.city ?? '',
    bankAccount: p?.private?.bankAccount ?? '',
    hrNotes: p?.hr?.notes ?? '',
  }
}

/**
 * Edits a person. HR edits every field; with `selfOnly` the person edits
 * their own contact details. Only changed fields are sent.
 */
export function PersonForm({
  person,
  selfOnly = false,
  submitLabel,
  pending,
  error,
  onSubmit,
  onCancel,
}: {
  person?: Person
  selfOnly?: boolean
  submitLabel: string
  pending: boolean
  error: unknown
  onSubmit: (changes: PersonInput) => void
  onCancel?: () => void
}) {
  const initial = valuesOf(person)
  const [values, setValues] = useState<Values>(initial)
  const units = useOrgUnits()
  const people = usePeople()
  const fieldError = error instanceof ApiError ? error.field : undefined

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const changes: PersonInput = {}
    for (const k of Object.keys(values) as Key[]) {
      if (values[k] !== initial[k] || (!person && values[k] !== '')) (changes as Record<string, string>)[k] = values[k]
    }
    onSubmit(changes)
  }

  const set = (k: Key) => (e: { target: { value: string } }) => setValues((v) => ({ ...v, [k]: e.target.value }))

  const control = (f: FieldDef) => {
    const common = { value: values[f.key], onChange: set(f.key), 'aria-invalid': fieldError === f.key || undefined }
    switch (f.type) {
      case 'textarea':
        return <Textarea rows={4} {...common} />
      case 'employment':
        return (
          <Select {...common}>
            {Object.entries(employmentTypes).map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </Select>
        )
      case 'unit':
        return (
          <Select {...common}>
            <option value="">Ingen</option>
            {unitTree(units.data ?? []).map(({ unit, depth }) => (
              <option key={unit.id} value={unit.id}>
                {' '.repeat(depth * 3) + unit.name}
              </option>
            ))}
          </Select>
        )
      case 'manager':
        return (
          <Select {...common}>
            <option value="">Ingen</option>
            {(people.data ?? [])
              .filter((p) => p.id !== person?.id && (p.status !== 'former' || p.id === values.managerId))
              .map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                  {p.title ? ` (${p.title})` : ''}
                </option>
              ))}
          </Select>
        )
      default:
        return <Input type={f.type ?? 'text'} required={f.key === 'email'} {...common} />
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4">
      {groups.map((g) => {
        const fields = g.fields.filter((f) => !selfOnly || f.self)
        if (fields.length === 0) return null
        return (
          <Card key={g.title} title={g.title}>
            {g.note && <p className="-mt-2 mb-3 text-xs text-slate-500">{g.note}</p>}
            <div className="grid gap-3 sm:grid-cols-2">
              {fields.map((f) => (
                <Field key={f.key} label={f.label} help={f.help} className={f.wide ? 'sm:col-span-2' : undefined}>
                  {control(f)}
                </Field>
              ))}
            </div>
          </Card>
        )
      })}
      <ErrorText error={error} />
      <div className="flex gap-2">
        <Button type="submit" disabled={pending}>
          {submitLabel}
        </Button>
        {onCancel && (
          <Button variant="secondary" onClick={onCancel}>
            Avbryt
          </Button>
        )}
      </div>
    </form>
  )
}
