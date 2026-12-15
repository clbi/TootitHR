/** Labels, query keys and date helpers of the reviews module. */
import type { Schemas } from '../api/client.ts'

export type ReviewKind = Schemas['ReviewKind']
export type ReviewStatus = Schemas['ReviewStatus']
export type GoalStatus = Schemas['GoalStatus']

export const kindLabels: Record<ReviewKind, string> = {
  development: 'Medarbetarsamtal',
  salary: 'Lönesamtal',
  follow_up: 'Uppföljning',
}

export const statusLabels: Record<ReviewStatus, string> = {
  planned: 'Planerat',
  held: 'Genomfört',
  cancelled: 'Inställt',
}

export const goalStatusLabels: Record<GoalStatus, string> = {
  open: 'Pågår',
  done: 'Klart',
  dropped: 'Struket',
}

export const reviewKeys = {
  all: ['reviews'] as const,
  list: (personId?: string) => ['reviews', 'list', personId ?? ''] as const,
  one: (id: string) => ['reviews', 'one', id] as const,
  people: ['reviews', 'people'] as const,
  goals: (personId?: string) => ['reviews', 'goals', personId ?? ''] as const,
}

/** An ISO time as the value of a datetime-local input, in local time. */
export function toLocalInput(iso?: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/** The value of a datetime-local input as an ISO time, or '' when empty. */
export function fromLocalInput(v: string): string {
  if (!v) return ''
  const d = new Date(v)
  return Number.isNaN(d.getTime()) ? '' : d.toISOString()
}
