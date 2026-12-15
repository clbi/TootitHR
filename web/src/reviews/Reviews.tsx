import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { useState, type FormEvent } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { formatDateTime } from '../lib/format.ts'
import { Badge, Button, Card, Empty, ErrorText, Field, Input, Loading, PageHeader, Select } from '../ui/ui.tsx'
import { GoalList } from './Goals.tsx'
import { fromLocalInput, kindLabels, reviewKeys, statusLabels, type ReviewKind, type ReviewStatus } from './labels.ts'

type Summary = Schemas['ReviewSummary']

function useReviews(personId?: string) {
  const client = useApi()
  return useQuery({
    queryKey: reviewKeys.list(personId),
    queryFn: async () => throwIfError(await client.GET('/reviews', { params: { query: personId ? { personId } : {} } })).reviews,
  })
}

function useGoals(personId?: string) {
  const client = useApi()
  return useQuery({
    queryKey: reviewKeys.goals(personId),
    queryFn: async () => throwIfError(await client.GET('/goals', { params: { query: personId ? { personId } : {} } })).goals,
  })
}

/**
 * The reviews page: the caller's own reviews and goals, the reviews of
 * their reports, and for HR all reviews. Managers and HR plan new ones.
 */
export function Reviews() {
  const client = useApi()
  const people = useQuery({ queryKey: reviewKeys.people, queryFn: async () => throwIfError(await client.GET('/reviews/people')).people })
  const reviews = useReviews()
  const goals = useGoals()
  const mine = goals.data
  return (
    <div className="max-w-5xl space-y-6">
      <PageHeader title="Samtal och mål" description="Medarbetarsamtal, lönesamtal och uppföljningar, med anteckningar och mål." />
      {people.data && people.data.length > 0 && <PlanForm people={people.data} />}
      <Card title="Samtal">
        <ReviewList query={reviews} showPerson />
      </Card>
      {mine && mine.length > 0 && <MyGoals goals={mine} />}
    </div>
  )
}

function MyGoals({ goals }: { goals: Schemas['Goal'][] }) {
  return (
    <Card title="Mina mål">
      <GoalList goals={goals} personId={goals[0].personId} />
    </Card>
  )
}

/** One person's reviews and goals, for embedding on a person's page. */
export function PersonReviews({ personId }: { personId: string }) {
  const reviews = useReviews(personId)
  const goals = useGoals(personId)
  if (reviews.error) return null
  return (
    <Card title="Samtal och mål">
      <ReviewList query={reviews} />
      {goals.data && (
        <div className="mt-6">
          <h3 className="mb-2 text-sm font-semibold">Mål</h3>
          <GoalList goals={goals.data} personId={personId} />
        </div>
      )}
    </Card>
  )
}

const statusTones: Record<ReviewStatus, 'brand' | 'green' | 'slate'> = { planned: 'brand', held: 'green', cancelled: 'slate' }

function ReviewList({ query, showPerson }: { query: ReturnType<typeof useReviews>; showPerson?: boolean }) {
  if (query.isPending) return <Loading />
  if (query.error) return <ErrorText error={query.error} />
  if (query.data.length === 0) return <Empty>Inga samtal än.</Empty>
  return (
    <ul className="-my-2 divide-y divide-slate-200">
      {query.data.map((r) => (
        <ReviewRow key={r.id} review={r} showPerson={showPerson} />
      ))}
    </ul>
  )
}

function ReviewRow({ review, showPerson }: { review: Summary; showPerson?: boolean }) {
  return (
    <li className="py-3 text-sm">
      <Link to="/reviews/$reviewId" params={{ reviewId: review.id }} className="flex flex-wrap items-center gap-x-3 gap-y-1 hover:text-brand-700">
        <span className="min-w-0 flex-1 basis-64">
          <span className="font-medium">
            {kindLabels[review.kind]}
            {showPerson && ` med ${review.personName}`}
          </span>
          <span className="ml-2">
            <Badge tone={statusTones[review.status]}>{statusLabels[review.status]}</Badge>
          </span>
          <span className="block text-xs text-slate-500">
            {review.scheduledAt ? formatDateTime(review.scheduledAt) : 'Ingen tid bokad'}
            {review.holderName && ` · hålls av ${review.holderName}`}
            {review.goalCount > 0 && ` · ${review.goalCount} mål`}
          </span>
        </span>
      </Link>
    </li>
  )
}

function PlanForm({ people }: { people: Schemas['PersonRef'][] }) {
  const client = useApi()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [personId, setPersonId] = useState(people[0].id)
  const [kind, setKind] = useState<ReviewKind>('development')
  const [at, setAt] = useState('')
  const plan = useMutation({
    mutationFn: async (body: Schemas['CreateReviewRequest']) => throwIfError(await client.POST('/reviews', { body })),
    onSuccess: (review) => {
      void qc.invalidateQueries({ queryKey: reviewKeys.all })
      void navigate({ to: '/reviews/$reviewId', params: { reviewId: review.id } })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    plan.mutate({ personId, kind, scheduledAt: fromLocalInput(at) || undefined })
  }
  return (
    <Card title="Planera ett samtal">
      <form onSubmit={submit} className="flex flex-wrap items-end gap-3">
        <Field label="Med" className="w-full sm:w-56">
          <Select value={personId} onChange={(e) => setPersonId(e.target.value)}>
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name || p.email}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="Typ">
          <Select value={kind} onChange={(e) => setKind(e.target.value as ReviewKind)}>
            {Object.entries(kindLabels).map(([v, label]) => (
              <option key={v} value={v}>
                {label}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="När">
          <Input type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} />
        </Field>
        <Button type="submit" disabled={plan.isPending}>
          Planera
        </Button>
      </form>
      <div className="mt-2">
        <ErrorText error={plan.error} />
      </div>
    </Card>
  )
}
