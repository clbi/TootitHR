import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { errorMessage, useApi, useCurrentUser } from '../lib/api.ts'
import { Button, Loading, PageHeader } from '../ui/ui.tsx'

type View = Schemas['Settings']
type Field = Schemas['SettingField']
type Section = Schemas['SettingsSection']

const key = ['admin', 'settings'] as const

/**
 * Installation settings that admins change in the app: email, backups,
 * object storage and sign-in. A setting whose
 * environment variable is set on the server is shown but locked.
 */
export function Settings() {
  const { admin } = useCurrentUser()
  const client = useApi()
  const settings = useQuery({
    queryKey: key,
    queryFn: async () => throwIfError(await client.GET('/admin/settings', {})),
    enabled: admin,
  })
  if (!admin) return <p className="text-sm text-slate-500">Bara administratörer kan ändra inställningar.</p>
  return (
    <section aria-label="Inställningar" className="max-w-3xl">
      <PageHeader title="Inställningar" description="Ändringar gäller så fort du sparar. En miljövariabel som är satt på servern vinner över det du sparar här." />
      {settings.isPending && <Loading />}
      {settings.error && <p className="text-sm text-red-600">{errorMessage(settings.error)}</p>}
      {settings.data && !settings.data.secretsEnabled && (
        <p className="mb-4 rounded bg-amber-50 p-3 text-sm text-amber-900">
          Lösenord och nycklar kan inte sparas förrän TOOTITHR_SECRET_KEY är satt på servern. Den krypterar dem i databasen.
        </p>
      )}
      {settings.data?.sections.map((s) => <SectionForm key={s.id} section={s} view={settings.data} />)}
    </section>
  )
}

function SectionForm({ section, view }: { section: Section; view: View }) {
  const client = useApi()
  const qc = useQueryClient()
  // Changed values by key; a key that is absent keeps its saved value.
  const [draft, setDraft] = useState<Record<string, string>>({})
  const save = useMutation({
    mutationFn: async (values: Record<string, string>) => throwIfError(await client.PUT('/admin/settings', { body: { values } })),
    onSuccess: (data) => {
      qc.setQueryData(key, data)
      setDraft({})
    },
  })
  const current = (k: string) => (k in draft ? draft[k] : (view.values[k]?.value ?? ''))
  const set = (k: string, v: string) => {
    save.reset()
    setDraft((d) => ({ ...d, [k]: v }))
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate(draft)
  }
  const providerIds = section.id === 'signin' ? splitList(current('TOOTITHR_OIDC_PROVIDERS')) : []
  return (
    <form onSubmit={submit} aria-label={section.title} className="mb-6 rounded-lg border border-slate-200 bg-white p-4 shadow-sm sm:p-5">
      <h2 className="text-sm font-semibold">{section.title}</h2>
      {section.description && <p className="mb-3 text-sm text-slate-500">{section.description}</p>}
      <div className="flex flex-col gap-3">
        {section.fields.map((f) => (
          <FieldInput key={f.key} field={f} view={view} value={current(f.key)} changed={f.key in draft} onChange={(v) => set(f.key, v)} />
        ))}
        {providerIds.map((id) => (
          <fieldset key={id} className="rounded border border-slate-200 p-3">
            <legend className="px-1 text-sm font-medium">Identitetsleverantör {id}</legend>
            <div className="flex flex-col gap-3">
              {view.providerFields.map((pf) => {
                const k = `TOOTITHR_OIDC_${id.toUpperCase()}_${pf.key}`
                return <FieldInput key={k} field={{ ...pf, key: k }} view={view} value={current(k)} changed={k in draft} onChange={(v) => set(k, v)} />
              })}
            </div>
          </fieldset>
        ))}
      </div>
      <div className="mt-4 flex items-center gap-3">
        <Button type="submit" aria-label={`Spara ${section.title.toLowerCase()}`} disabled={save.isPending || Object.keys(draft).length === 0}>
          Spara
        </Button>
        {save.isSuccess && <span className="text-sm text-green-700">Sparat och i bruk</span>}
        {save.error && <span className="text-sm text-red-600">{errorMessage(save.error)}</span>}
      </div>
    </form>
  )
}

function splitList(v: string) {
  return v
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter((s) => /^[a-z][a-z0-9_]*$/.test(s))
}

const input = 'w-full rounded-md border border-slate-300 bg-white px-3 py-1.5 text-sm outline-none focus:border-brand-500 focus:ring-2 focus:ring-brand-100 disabled:bg-slate-100 disabled:text-slate-500'

function FieldInput({ field, view, value, changed, onChange }: { field: Field; view: View; value: string; changed: boolean; onChange: (v: string) => void }) {
  const state = view.values[field.key] ?? { value: '', set: false, locked: false }
  const id = `setting-${field.key}`
  const disabled = state.locked || (field.secret && !view.secretsEnabled)
  let control
  if (field.secret) {
    control = (
      <div className="flex gap-2">
        <input
          id={id}
          type="password"
          autoComplete="new-password"
          className={input}
          disabled={disabled}
          value={value}
          placeholder={state.set && !changed ? 'Sparat; skriv för att ersätta' : ''}
          onChange={(e) => onChange(e.target.value)}
        />
        {state.set && !state.locked && (
          <button type="button" className="shrink-0 text-xs text-slate-500 hover:text-red-700" onClick={() => onChange('')}>
            Ta bort
          </button>
        )}
      </div>
    )
  } else if (field.kind === 'bool' || field.kind === 'select') {
    const options = field.kind === 'bool' ? ['', 'true', 'false'] : (field.options ?? [])
    control = (
      <select id={id} className={input} disabled={disabled} value={value} onChange={(e) => onChange(e.target.value)}>
        {!options.includes('') && <option value="">Standard{field.default ? ` (${field.default})` : ''}</option>}
        {options.map((o) => (
          <option key={o} value={o}>
            {o === '' ? (field.kind === 'bool' ? `Standard${field.default ? ` (${field.default === 'true' ? 'på' : 'av'})` : ''}` : field.default ? `Standard (${field.default})` : 'Av') : field.kind === 'bool' ? (o === 'true' ? 'På' : 'Av') : o}
          </option>
        ))}
      </select>
    )
  } else {
    control = (
      <input
        id={id}
        type={field.kind === 'number' ? 'number' : 'text'}
        className={input}
        disabled={disabled}
        value={value}
        placeholder={field.default ?? ''}
        onChange={(e) => onChange(e.target.value)}
      />
    )
  }
  return (
    <div className="grid grid-cols-1 items-start gap-1 sm:grid-cols-[12rem_1fr] sm:gap-3">
      <label htmlFor={id} className="pt-1 text-sm">
        {field.label}
        <span className="block font-mono text-[10px] text-slate-400">{field.key}</span>
      </label>
      <div>
        {control}
        {state.locked && <p className="mt-1 text-xs text-amber-700">Satt av en miljövariabel på servern.</p>}
        {field.help && <p className="mt-1 text-xs text-slate-500">{field.help}</p>}
      </div>
    </div>
  )
}
