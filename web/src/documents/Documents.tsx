import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, FileText, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi, useCurrentUser } from '../lib/api.ts'
import { formatDate } from '../lib/format.ts'
import { categoryLabels, documentKeys, formatSize, visibilityLabels, type Category, type Visibility } from './labels.ts'
import { Badge, Button, Card, Empty, ErrorText, Field, Input, Loading, PageHeader, Select } from '../ui/ui.tsx'

type Document = Schemas['Document']

function useDocuments(personId?: string) {
  const client = useApi()
  return useQuery({
    queryKey: documentKeys.list(personId),
    queryFn: async () =>
      throwIfError(await client.GET('/documents', { params: { query: personId ? { personId } : {} } })).documents,
  })
}

function usePeople() {
  const client = useApi()
  return useQuery({
    queryKey: documentKeys.people,
    queryFn: async () => throwIfError(await client.GET('/documents/people')).people,
  })
}

/**
 * The documents page: the caller's own documents, those of their reports
 * that are shared with managers, and for HR every document.
 */
export function Documents() {
  const me = useCurrentUser()
  const hr = me.hr || me.admin
  const [personId, setPersonId] = useState('')
  const people = usePeople()
  const docs = useDocuments(personId || undefined)
  return (
    <div className="max-w-5xl space-y-6">
      <PageHeader
        title="Dokument"
        description={
          hr
            ? 'Avtal, intyg och andra dokument om alla anställda och konsulter.'
            : 'Dina avtal och intyg, och dokument om dina medarbetare som delats med chefer.'
        }
      />
      {people.data && people.data.length > 0 && <UploadForm people={people.data} hr={hr} />}
      <Card
        title="Alla dokument"
        actions={
          people.data && people.data.length > 1 ? (
            <Select aria-label="Visa dokument för" value={personId} onChange={(e) => setPersonId(e.target.value)}>
              <option value="">Alla personer</option>
              {people.data.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name || p.email}
                </option>
              ))}
            </Select>
          ) : undefined
        }
      >
        <DocumentList query={docs} showPerson />
      </Card>
    </div>
  )
}

/**
 * The documents of one person, with upload, for embedding on a person's
 * page. Shows nothing when the caller may not see the person's documents.
 */
export function PersonDocuments({ personId }: { personId: string }) {
  const me = useCurrentUser()
  const docs = useDocuments(personId)
  const people = usePeople()
  const person = people.data?.find((p) => p.id === personId)
  if (docs.error) return null
  return (
    <Card title="Dokument">
      {person && <UploadForm people={[person]} hr={me.hr || me.admin} compact />}
      <DocumentList query={docs} />
    </Card>
  )
}

function DocumentList({ query, showPerson }: { query: ReturnType<typeof useDocuments>; showPerson?: boolean }) {
  if (query.isPending) return <Loading />
  if (query.error) return <ErrorText error={query.error} />
  if (query.data.length === 0) return <Empty>Inga dokument än.</Empty>
  return (
    <ul className="-my-2 divide-y divide-slate-200">
      {query.data.map((d) => (
        <DocumentRow key={d.id} doc={d} showPerson={showPerson} />
      ))}
    </ul>
  )
}

function DocumentRow({ doc, showPerson }: { doc: Document; showPerson?: boolean }) {
  const client = useApi()
  const qc = useQueryClient()
  const [confirming, setConfirming] = useState(false)
  const path = { params: { path: { documentId: doc.id } } }
  const refresh = () => void qc.invalidateQueries({ queryKey: documentKeys.all })
  const remove = useMutation({
    mutationFn: async () => {
      const res = await client.DELETE('/documents/{documentId}', path)
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: refresh,
  })
  const update = useMutation({
    mutationFn: async (body: Schemas['UpdateDocumentRequest']) => throwIfError(await client.PATCH('/documents/{documentId}', { ...path, body })),
    onSuccess: refresh,
  })
  const href = `/api/v1/documents/${doc.id}/content`
  return (
    <li className="py-3 text-sm">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <FileText className="size-5 shrink-0 text-slate-400" aria-hidden />
        <span className="min-w-0 flex-1 basis-64">
          <a href={`${href}?inline=1`} target="_blank" rel="noreferrer" className="font-medium text-brand-700 hover:underline">
            {doc.name}
          </a>
          <span className="ml-2 inline-flex gap-1">
            <Badge>{categoryLabels[doc.category]}</Badge>
            {doc.visibility === 'hr' && <Badge tone="amber">Endast HR</Badge>}
            {doc.visibility === 'manager' && <Badge tone="brand">Delat med chefer</Badge>}
          </span>
          <span className="block text-xs text-slate-500">
            {showPerson && <>{doc.personName} · </>}
            {formatDate(doc.createdAt)} · {formatSize(doc.size)}
            {doc.uploadedByName && <> · uppladdat av {doc.uploadedByName}</>}
          </span>
        </span>
        {!confirming && (
          <span className="flex flex-wrap items-center gap-1">
            {doc.canEdit && (
              <Select
                aria-label={`Vem ser ${doc.name}`}
                value={doc.visibility}
                disabled={update.isPending}
                onChange={(e) => update.mutate({ visibility: e.target.value as Visibility })}
              >
                {Object.entries(visibilityLabels).map(([v, label]) => (
                  <option key={v} value={v}>
                    {label}
                  </option>
                ))}
              </Select>
            )}
            <a href={href} download className="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 font-medium text-slate-600 hover:bg-slate-100">
              <Download className="size-4" aria-hidden />
              Ladda ner
            </a>
            {doc.canDelete && (
              <Button variant="danger" aria-label={`Ta bort ${doc.name}`} onClick={() => setConfirming(true)}>
                <Trash2 className="size-4" aria-hidden />
              </Button>
            )}
          </span>
        )}
        {confirming && (
          <span className="flex flex-wrap items-center gap-2">
            <span className="text-slate-600">Ta bort {doc.name}?</span>
            <Button className="bg-red-600 hover:bg-red-700" disabled={remove.isPending} onClick={() => remove.mutate()}>
              Ja, ta bort
            </Button>
            <Button variant="secondary" onClick={() => setConfirming(false)}>
              Avbryt
            </Button>
          </span>
        )}
      </div>
      <ErrorText error={remove.error ?? update.error} />
    </li>
  )
}

function UploadForm({ people, hr, compact }: { people: Schemas['PersonRef'][]; hr: boolean; compact?: boolean }) {
  const client = useApi()
  const qc = useQueryClient()
  const [fileKey, setFileKey] = useState(0)
  const self = people.find((p) => p.self)
  const [personId, setPersonId] = useState((self ?? people[0]).id)
  const [category, setCategory] = useState<Category>('other')
  const [visibility, setVisibility] = useState<Visibility>('person')
  const [file, setFile] = useState<File | null>(null)
  const person = people.find((p) => p.id === personId)
  // Managers file for their reports: those documents are always shared with managers.
  const managerUpload = !hr && person !== undefined && !person.self
  const upload = useMutation({
    mutationFn: async (f: File) => {
      const form = new FormData()
      form.append('file', f)
      form.append('category', category)
      if (!managerUpload) form.append('visibility', visibility)
      return throwIfError(
        await client.POST('/people/{personId}/documents', {
          params: { path: { personId } },
          body: {} as never,
          bodySerializer: () => form,
        }),
      )
    },
    onSuccess: () => {
      setFile(null)
      setFileKey((k) => k + 1)
      void qc.invalidateQueries({ queryKey: documentKeys.all })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (file) upload.mutate(file)
  }
  const form = (
    <form onSubmit={submit} className="flex flex-wrap items-end gap-3">
      {people.length > 1 && (
        <Field label="Person" className="w-full sm:w-56">
          <Select value={personId} onChange={(e) => setPersonId(e.target.value)}>
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.self ? `${p.name || p.email} (jag)` : p.name || p.email}
              </option>
            ))}
          </Select>
        </Field>
      )}
      <Field label="Fil" className="w-full sm:w-64">
        <Input key={fileKey} type="file" required onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
      </Field>
      <Field label="Typ">
        <Select value={category} onChange={(e) => setCategory(e.target.value as Category)}>
          {Object.entries(categoryLabels).map(([v, label]) => (
            <option key={v} value={v}>
              {label}
            </option>
          ))}
        </Select>
      </Field>
      {!managerUpload && (
        <Field label="Vem ser det">
          <Select value={visibility} onChange={(e) => setVisibility(e.target.value as Visibility)}>
            {Object.entries(visibilityLabels)
              .filter(([v]) => hr || v !== 'hr')
              .map(([v, label]) => (
                <option key={v} value={v}>
                  {label}
                </option>
              ))}
          </Select>
        </Field>
      )}
      <Button type="submit" disabled={!file || upload.isPending}>
        {upload.isPending ? 'Laddar upp…' : 'Ladda upp'}
      </Button>
      <div className="basis-full">
        {managerUpload && <p className="text-xs text-slate-500">Dokument du laddar upp för en medarbetare ser personen, chefer och HR.</p>}
        <ErrorText error={upload.error} />
      </div>
    </form>
  )
  return compact ? <div className="mb-4">{form}</div> : <Card title="Ladda upp dokument">{form}</Card>
}
