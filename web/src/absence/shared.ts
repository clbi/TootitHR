/** Shared data access and labels of the absence pages. */
import { useQuery } from '@tanstack/react-query'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'

export type Absence = Schemas['Absence']
export type KindCode = Schemas['AbsenceKindCode']
export type Status = Schemas['AbsenceStatus']

/** Query keys; every absence mutation invalidates ['absence']. */
export const absenceKeys = {
  all: ['absence'] as const,
  kinds: ['absence', 'kinds'] as const,
  list: (query: Record<string, string>) => ['absence', 'list', query] as const,
  approvals: ['absence', 'approvals'] as const,
  balance: (personId: string | undefined, year: number) => ['absence', 'balance', personId ?? 'me', year] as const,
  holidays: (year: number) => ['absence', 'holidays', year] as const,
}

export const statusLabel: Record<Status, string> = {
  pending: 'Väntar på attest',
  approved: 'Godkänd',
  rejected: 'Avslagen',
  reported: 'Anmäld',
  cancelled: 'Återkallad',
}

export const statusTone: Record<Status, 'slate' | 'brand' | 'green' | 'amber' | 'red'> = {
  pending: 'amber',
  approved: 'green',
  rejected: 'red',
  reported: 'brand',
  cancelled: 'slate',
}

/** Calendar colours per kind (Tailwind classes). */
export const kindColor: Record<KindCode, string> = {
  vacation: 'bg-emerald-400',
  sick: 'bg-rose-400',
  vab: 'bg-orange-400',
  parental: 'bg-sky-400',
  leave: 'bg-violet-400',
  other: 'bg-slate-400',
}

export function useKinds() {
  const client = useApi()
  return useQuery({ queryKey: absenceKeys.kinds, queryFn: async () => throwIfError(await client.GET('/absence/kinds')), staleTime: Infinity })
}

export function useKindNames(): Record<string, string> {
  const kinds = useKinds().data ?? []
  return Object.fromEntries(kinds.map((k) => [k.code, k.name]))
}

export function useHolidays(year: number) {
  const client = useApi()
  return useQuery({
    queryKey: absenceKeys.holidays(year),
    queryFn: async () => throwIfError(await client.GET('/absence/holidays', { params: { query: { year } } })),
    staleTime: Infinity,
  })
}

export function useBalance(year: number, personId?: string) {
  const client = useApi()
  return useQuery({
    queryKey: absenceKeys.balance(personId, year),
    queryFn: async () => throwIfError(await client.GET('/absence/balance', { params: { query: { year, personId } } })),
  })
}

/** A local date as YYYY-MM-DD. */
export function isoDate(d: Date): string {
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

/** The period of an absence in words: "2027-01-11 – 2027-01-15, 50 %". */
export function period(a: Pick<Absence, 'startDate' | 'endDate' | 'extent'>): string {
  let s = a.startDate
  if (!a.endDate) s += ' – tills vidare'
  else if (a.endDate !== a.startDate) s += ' – ' + a.endDate
  if (a.extent < 100) s += `, ${a.extent} %`
  return s
}

/** Days with a Swedish decimal comma: 2,5 dagar. */
export function formatDays(n: number): string {
  const v = Number.isInteger(n) ? String(n) : n.toFixed(1).replace('.', ',')
  return `${v} ${n === 1 ? 'dag' : 'dagar'}`
}
