import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from '@tanstack/react-router'
import { ArrowLeft } from 'lucide-react'
import { useState } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { formatDateTime } from '../lib/format.ts'
import { Button, Card, ErrorText, Field, Input, Loading, PageHeader, Select, Textarea } from '../ui/ui.tsx'
import { GoalList } from './Goals.tsx'
import { fromLocalInput, kindLabels, reviewKeys, statusLabels, toLocalInput, type ReviewKind, type ReviewStatus } from './labels.ts'

type Review = Schemas['Review']
type Update = Schemas['UpdateReviewRequest']

/** One review: time and status, the three texts and the person's goals. */
export function ReviewPage() {
  const { reviewId = '' } = useParams({ strict: false })
  const client = useApi()
  const review = useQuery({
    queryKey: reviewKeys.one(reviewId),
    queryFn: async () => throwIfError(await client.GET('/reviews/{reviewId}', { params: { path: { reviewId } } })),
  })
  return (
    <div className="max-w-4xl space-y-6">
      <Link to="/reviews" className="inline-flex items-center gap-1 text-sm text-slate-600 hover:text-brand-700">
        <ArrowLeft className="size-4" aria-hidden />
        Alla samtal
      </Link>
      {review.isPending && <Loading />}
      <ErrorText error={review.error} />
      {review.data && <ReviewView key={review.data.id + review.data.updatedAt} review={review.data} />}
    </div>
  )
}

function ReviewView({ review }: { review: Review }) {
  const client = useApi()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const path = { params: { path: { reviewId: review.id } } }
  const update = useMutation({
    mutationFn: async (body: Update) => throwIfError(await client.PATCH('/reviews/{reviewId}', { ...path, body })),
    onSuccess: (r) => {
      qc.setQueryData(reviewKeys.one(r.id), r)
      void qc.invalidateQueries({ queryKey: ['reviews', 'list'] })
    },
  })
  const remove = useMutation({
    mutationFn: async () => {
      const res = await client.DELETE('/reviews/{reviewId}', path)
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: reviewKeys.all })
      void navigate({ to: '/reviews' })
    },
  })
  const [confirming, setConfirming] = useState(false)
  return (
    <>
      <PageHeader
        title={`${kindLabels[review.kind]} med ${review.personName}`}
        description={
          <>
            {review.scheduledAt ? formatDateTime(review.scheduledAt) : 'Ingen tid bokad'}
            {review.holderName && ` · hålls av ${review.holderName}`} · {statusLabels[review.status]}
          </>
        }
        actions={
          review.canManage &&
          (confirming ? (
            <>
              <span className="text-sm text-slate-600">Ta bort samtalet? Målen finns kvar.</span>
              <Button className="bg-red-600 hover:bg-red-700" disabled={remove.isPending} onClick={() => remove.mutate()}>
                Ja, ta bort
              </Button>
              <Button variant="secondary" onClick={() => setConfirming(false)}>
                Avbryt
              </Button>
            </>
          ) : (
            <Button variant="danger" onClick={() => setConfirming(true)}>
              Ta bort
            </Button>
          ))
        }
      />
      <ErrorText error={remove.error} />
      {review.canManage && <Planning review={review} update={update} />}
      <TextCard
        title="Förberedelse"
        help={review.canPrepare ? 'Skriv vad du vill ta upp. Din chef och HR läser det.' : 'Skrivs av medarbetaren inför samtalet.'}
        value={review.preparation}
        editable={review.canPrepare}
        onSave={(preparation) => update.mutate({ preparation })}
        pending={update.isPending}
      />
      <TextCard
        title="Anteckningar"
        help="Från samtalet. Medarbetaren ser dem."
        value={review.notes}
        editable={review.canManage}
        onSave={(notes) => update.mutate({ notes })}
        pending={update.isPending}
      />
      {review.managerNotes !== undefined && (
        <TextCard
          title="Chefens anteckningar"
          help="Bara chefer och HR ser dem, aldrig medarbetaren."
          value={review.managerNotes}
          editable={review.canManage}
          onSave={(managerNotes) => update.mutate({ managerNotes })}
          pending={update.isPending}
        />
      )}
      <ErrorText error={update.error} />
      <Card title="Mål">
        <GoalList goals={review.goals} personId={review.personId} reviewId={review.id} />
      </Card>
    </>
  )
}

function Planning({ review, update }: { review: Review; update: { mutate: (u: Update) => void; isPending: boolean } }) {
  const [at, setAt] = useState(toLocalInput(review.scheduledAt))
  return (
    <Card>
      <div className="flex flex-wrap items-end gap-3">
        <Field label="Typ">
          <Select value={review.kind} disabled={update.isPending} onChange={(e) => update.mutate({ kind: e.target.value as ReviewKind })}>
            {Object.entries(kindLabels).map(([v, label]) => (
              <option key={v} value={v}>
                {label}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="Status">
          <Select value={review.status} disabled={update.isPending} onChange={(e) => update.mutate({ status: e.target.value as ReviewStatus })}>
            {Object.entries(statusLabels).map(([v, label]) => (
              <option key={v} value={v}>
                {label}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="När">
          <Input type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} />
        </Field>
        <Button variant="secondary" disabled={update.isPending || at === toLocalInput(review.scheduledAt)} onClick={() => update.mutate({ scheduledAt: fromLocalInput(at) })}>
          Spara tid
        </Button>
      </div>
    </Card>
  )
}

function TextCard({
  title,
  help,
  value,
  editable,
  onSave,
  pending,
}: {
  title: string
  help: string
  value: string
  editable: boolean
  onSave: (v: string) => void
  pending: boolean
}) {
  const [text, setText] = useState(value)
  return (
    <Card title={title}>
      <p className="mb-2 text-xs text-slate-500">{help}</p>
      {editable ? (
        <div className="space-y-2">
          <Textarea aria-label={title} rows={6} className="w-full" value={text} onChange={(e) => setText(e.target.value)} />
          <Button disabled={pending || text === value} onClick={() => onSave(text)}>
            Spara
          </Button>
        </div>
      ) : (
        <p className="whitespace-pre-wrap text-sm text-slate-700">{value || '–'}</p>
      )}
    </Card>
  )
}
