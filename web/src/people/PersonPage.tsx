import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from '@tanstack/react-router'
import { Lock, Pencil } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { PersonAbsence } from '../absence/PersonAbsence.tsx'
import { throwIfError } from '../api/client.ts'
import { PersonDocuments } from '../documents/Documents.tsx'
import { PersonReviews } from '../reviews/Reviews.tsx'
import { useApi, useAuthConfig } from '../lib/api.ts'
import { formatDate } from '../lib/format.ts'
import { Badge, Button, Card, Empty, ErrorText, Input, Loading, PageHeader } from '../ui/ui.tsx'
import { Avatar } from './Directory.tsx'
import { PersonForm } from './PersonForm.tsx'
import { employmentTypes, peopleKeys, statusLabels, useMyPerson, usePeople, usePerson, type Person, type PersonInput } from './data.ts'

/** /people/$personId: one person, with what the viewer may see. */
export function PersonPage() {
  const { personId } = useParams({ from: '/signed-in/people/$personId' })
  const person = usePerson(personId)
  if (person.isPending) return <Loading />
  if (person.error) return <ErrorText error={person.error} />
  return <PersonDetails person={person.data} />
}

/** /profile: the signed-in user's own record. */
export function MyProfile() {
  const me = useMyPerson()
  if (me.isPending) return <Loading />
  if (me.error) return <ErrorText error={me.error} />
  if (!me.data)
    return (
      <div className="max-w-2xl">
        <PageHeader title="Min profil" />
        <Empty>Du finns inte i personregistret än. HR lägger till dig med samma e-postadress som du loggar in med.</Empty>
      </div>
    )
  return <PersonDetails person={me.data} />
}

/** New person (HR). */
export function NewPerson() {
  const client = useApi()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const create = useMutation({
    mutationFn: async (body: PersonInput) => throwIfError(await client.POST('/people', { body })),
    onSuccess: (p) => {
      void qc.invalidateQueries({ queryKey: peopleKeys.all })
      void qc.invalidateQueries({ queryKey: peopleKeys.units })
      void navigate({ to: '/people/$personId', params: { personId: p.id } })
    },
  })
  return (
    <div className="max-w-3xl">
      <PageHeader title="Ny person" description="Lägg till en anställd eller konsult. Personen kopplas till sitt konto när hen loggar in med samma e-postadress." />
      <PersonForm submitLabel="Lägg till" pending={create.isPending} error={create.error} onSubmit={(b) => create.mutate(b)} onCancel={() => void navigate({ to: '/people' })} />
    </div>
  )
}

function PersonDetails({ person: p }: { person: Person }) {
  const client = useApi()
  const qc = useQueryClient()
  const [editing, setEditing] = useState(false)
  const canEdit = p.access === 'hr' || p.access === 'self'
  const update = useMutation({
    mutationFn: async (body: PersonInput) => throwIfError(await client.PATCH('/people/{personId}', { params: { path: { personId: p.id } }, body })),
    onSuccess: (updated) => {
      qc.setQueryData(peopleKeys.person(p.id), updated)
      void qc.invalidateQueries({ queryKey: peopleKeys.all })
      void qc.invalidateQueries({ queryKey: peopleKeys.units })
      setEditing(false)
    },
  })

  if (editing) {
    return (
      <div className="max-w-3xl">
        <PageHeader title={`Ändra ${p.name}`} description={p.access === 'self' ? 'Du kan ändra dina kontaktuppgifter. Övriga uppgifter ändras av HR.' : undefined} />
        <PersonForm
          person={p}
          selfOnly={p.access === 'self'}
          submitLabel="Spara"
          pending={update.isPending}
          error={update.error}
          onSubmit={(b) => (Object.keys(b).length ? update.mutate(b) : setEditing(false))}
          onCancel={() => {
            update.reset()
            setEditing(false)
          }}
        />
      </div>
    )
  }

  return (
    <div className="max-w-4xl space-y-6">
      <div className="flex flex-wrap items-center gap-4">
        <Avatar name={p.name} size="lg" />
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold tracking-tight">{p.name}</h1>
          <p className="text-sm text-slate-500">{[p.title, p.orgUnitName].filter(Boolean).join(' · ') || '–'}</p>
          <div className="mt-1 flex flex-wrap gap-1">
            <Badge tone="brand">{employmentTypes[p.employmentType]}</Badge>
            {p.status !== 'current' && <Badge tone={p.status === 'upcoming' ? 'green' : 'amber'}>{statusLabels[p.status]}</Badge>}
            {p.hr && !p.hr.hasAccount && <Badge>Inget konto än</Badge>}
          </div>
        </div>
        {canEdit && (
          <Button variant="secondary" onClick={() => setEditing(true)}>
            <Pencil className="size-4" aria-hidden />
            {p.access === 'self' ? 'Ändra mina uppgifter' : 'Ändra'}
          </Button>
        )}
      </div>

      <div className="grid gap-4 md:grid-cols-2">
        <Card title="Kontakt">
          <Facts>
            <Fact label="E-post">
              <a className="text-brand-700 hover:underline" href={`mailto:${p.email}`}>
                {p.email}
              </a>
            </Fact>
            <Fact label="Telefon">{p.workPhone}</Fact>
            <Fact label="Kontor/ort">{p.location}</Fact>
            <Fact label="Avdelning">{p.orgUnitName}</Fact>
            <Fact label="Chef">
              {p.managerId && (
                <Link to="/people/$personId" params={{ personId: p.managerId }} className="text-brand-700 hover:underline">
                  {p.managerName}
                </Link>
              )}
            </Fact>
          </Facts>
        </Card>

        {p.employment && (
          <Card title="Anställning">
            <Facts>
              <Fact label="Anställningsform">{employmentTypes[p.employmentType]}</Fact>
              <Fact label="Anställningsnr">{p.employment.employeeNumber}</Fact>
              {p.employmentType === 'consultant' && <Fact label="Konsultbolag">{p.employment.company}</Fact>}
              <Fact label="Startdatum">{p.employment.startDate && formatDate(p.employment.startDate)}</Fact>
              <Fact label="Slutdatum">{p.employment.endDate && formatDate(p.employment.endDate)}</Fact>
              <Fact label="Anhörig">{p.employment.emergencyContact}</Fact>
            </Facts>
          </Card>
        )}

        {p.private && (
          <Card
            title="Personuppgifter"
            actions={
              <span className="inline-flex items-center gap-1 text-xs text-slate-500" title="Syns bara för personen själv och HR">
                <Lock className="size-3.5" aria-hidden />
                Känsligt
              </span>
            }
          >
            <Facts>
              <Fact label="Personnummer">{p.private.personalNumber}</Fact>
              <Fact label="Födelsedatum">{p.private.birthDate && formatDate(p.private.birthDate)}</Fact>
              <Fact label="Privat e-post">{p.private.privateEmail}</Fact>
              <Fact label="Privat telefon">{p.private.privatePhone}</Fact>
              <Fact label="Adress">{[p.private.streetAddress, [p.private.postalCode, p.private.city].filter(Boolean).join(' ')].filter(Boolean).join(', ')}</Fact>
              <Fact label="Bankkonto">{p.private.bankAccount}</Fact>
            </Facts>
          </Card>
        )}

        {p.hr && !p.hr.hasAccount && p.status !== 'former' && <Invite person={p} />}

        {p.hr && (
          <Card title="HR-anteckningar">
            {p.hr.notes ? <p className="whitespace-pre-wrap text-sm">{p.hr.notes}</p> : <p className="text-sm text-slate-500">Inga anteckningar.</p>}
          </Card>
        )}

        <Reports person={p} />

        {p.access !== 'directory' && <PersonAbsence personId={p.id} editable={p.access === 'hr'} />}
      </div>

      {p.access !== 'directory' && <PersonDocuments personId={p.id} />}
      {p.access !== 'directory' && <PersonReviews personId={p.id} />}
    </div>
  )
}

/** HR gives a person without an account a way to sign in. */
function Invite({ person }: { person: Person }) {
  const client = useApi()
  const config = useAuthConfig()
  const [copied, setCopied] = useState(false)
  const invite = useMutation({
    // The person is not refetched, so the link stays on screen until the page is left.
    mutationFn: async () => throwIfError(await client.POST('/people/{personId}/invite', { params: { path: { personId: person.id } } })),
  })
  const sso = config.data?.providers.map((p) => p.name).join(' eller ')
  const res = invite.data
  return (
    <Card title="Konto">
      {!res && (
        <>
          <p className="mb-3 text-sm text-slate-600">
            {person.name} har inget konto än.
            {sso && ` Med ${sso} behövs ingen inbjudan: kontot skapas första gången personen loggar in med ${person.email}.`}
          </p>
          {config.data?.localAccounts && (
            <Button variant="secondary" disabled={invite.isPending} onClick={() => invite.mutate()}>
              Bjud in
            </Button>
          )}
          <div className="mt-2">
            <ErrorText error={invite.error} />
          </div>
        </>
      )}
      {res?.linked && <p className="text-sm text-green-700">Personen hade redan ett konto med {person.email}. Det är nu kopplat.</p>}
      {res?.setupUrl && (
        <div className="space-y-2 text-sm">
          <p>
            {res.emailed ? `Inbjudan är skickad till ${person.email}. ` : `Skicka länken till ${person.email}. `}
            Länken fungerar en gång och gäller till {res.expiresAt && new Date(res.expiresAt).toLocaleString('sv-SE', { dateStyle: 'short', timeStyle: 'short' })}.
          </p>
          <div className="flex gap-2">
            <Input readOnly aria-label="Länk" value={res.setupUrl} onFocus={(e) => e.target.select()} className="min-w-0 flex-1 font-mono text-xs" />
            <Button variant="secondary" onClick={() => void navigator.clipboard?.writeText(res.setupUrl).then(() => setCopied(true))}>
              {copied ? 'Kopierad' : 'Kopiera'}
            </Button>
          </div>
        </div>
      )}
    </Card>
  )
}

/** The people who report directly to the person. */
function Reports({ person }: { person: Person }) {
  const people = usePeople()
  const reports = (people.data ?? []).filter((r) => r.managerId === person.id && r.status !== 'former')
  if (reports.length === 0) return null
  return (
    <Card title={`Medarbetare (${reports.length})`}>
      <ul className="space-y-2 text-sm">
        {reports.map((r) => (
          <li key={r.id} className="flex items-center gap-2">
            <Avatar name={r.name} />
            <span className="min-w-0">
              <Link to="/people/$personId" params={{ personId: r.id }} className="font-medium hover:text-brand-700 hover:underline">
                {r.name}
              </Link>
              <span className="block truncate text-slate-500">{r.title}</span>
            </span>
          </li>
        ))}
      </ul>
    </Card>
  )
}

function Facts({ children }: { children: ReactNode }) {
  return <dl className="grid grid-cols-[9rem_1fr] gap-x-3 gap-y-2 text-sm">{children}</dl>
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-slate-500">{label}</dt>
      <dd className="min-w-0 break-words">{children || '–'}</dd>
    </>
  )
}
