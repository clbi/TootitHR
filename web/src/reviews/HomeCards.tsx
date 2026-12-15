/** The reviews module's card on the start page (see home.tsx). */
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { formatDateTime } from '../lib/format.ts'
import { Card } from '../ui/ui.tsx'
import { kindLabels, reviewKeys } from './labels.ts'

/** Planned reviews the person takes part in or holds; nothing when none. */
export function UpcomingReviewsCard() {
  const client = useApi()
  const reviews = useQuery({
    queryKey: [...reviewKeys.list(), 'planned'],
    queryFn: async () => throwIfError(await client.GET('/reviews', { params: { query: { status: 'planned' } } })).reviews,
  })
  const upcoming = (reviews.data ?? []).filter((r) => r.scheduledAt).sort((a, b) => (a.scheduledAt! < b.scheduledAt! ? -1 : 1)).slice(0, 5)
  if (upcoming.length === 0) return null
  return (
    <Card title="Kommande samtal">
      <ul className="space-y-2 text-sm">
        {upcoming.map((r) => (
          <li key={r.id}>
            <Link to="/reviews/$reviewId" params={{ reviewId: r.id }} className="flex items-baseline justify-between gap-3 hover:text-brand-700">
              <span className="min-w-0">
                <span className="font-medium">{kindLabels[r.kind]}</span>
                <span className="block truncate text-xs text-slate-500">{r.personName}</span>
              </span>
              <span className="shrink-0 text-xs text-slate-500">{formatDateTime(r.scheduledAt)}</span>
            </Link>
          </li>
        ))}
      </ul>
    </Card>
  )
}
