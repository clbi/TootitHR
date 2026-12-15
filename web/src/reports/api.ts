/** Data access of the reports module (internal/reports). */
import { useQuery } from '@tanstack/react-query'
import { ApiError, throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'

export type Headcount = Schemas['Headcount']
export type StaffChange = Schemas['StaffChange']
export type AbsenceReport = Schemas['AbsenceReport']

export const reportKeys = {
  headcount: (date?: string) => ['reports', 'headcount', date ?? 'today'] as const,
  newColleagues: ['reports', 'new-colleagues'] as const,
  absence: (from?: string, to?: string) => ['reports', 'absence', from ?? '', to ?? ''] as const,
}

/** Absence statistics of a period; null for someone who is neither HR nor manager. */
export function useAbsenceReport(from?: string, to?: string) {
  const client = useApi()
  return useQuery({
    queryKey: reportKeys.absence(from, to),
    queryFn: async (): Promise<AbsenceReport | null> => {
      try {
        return throwIfError(await client.GET('/reports/absence', { params: { query: { from, to } } }))
      } catch (err) {
        if (err instanceof ApiError && err.status === 403) return null
        throw err
      }
    },
  })
}

/**
 * Staff statistics: the company for HR, the reporting line for a manager.
 * data is null for someone who is neither (the API answers 403).
 */
export function useHeadcount(date?: string) {
  const client = useApi()
  return useQuery({
    queryKey: reportKeys.headcount(date),
    queryFn: async (): Promise<Headcount | null> => {
      try {
        return throwIfError(await client.GET('/reports/headcount', { params: { query: { date } } }))
      } catch (err) {
        if (err instanceof ApiError && err.status === 403) return null
        throw err
      }
    },
  })
}

export function useNewColleagues() {
  const client = useApi()
  return useQuery({
    queryKey: reportKeys.newColleagues,
    queryFn: async () => throwIfError(await client.GET('/reports/new-colleagues')).people,
  })
}

/** The address of a payroll export, downloaded by the browser. */
export function exportUrl(kind: 'staff' | 'absence', month: string, format: 'xlsx' | 'csv', consultants: boolean): string {
  const q = new URLSearchParams({ month, format })
  if (consultants) q.set('consultants', 'true')
  return `/api/v1/reports/${kind}-export?${q.toString()}`
}

/** Formats a number of days or a percentage the Swedish way. */
export function formatNumber(n: number | null | undefined, suffix = ''): string {
  return n == null ? '–' : `${n.toLocaleString('sv-SE')}${suffix}`
}

/** YYYY-MM of a date in local time. */
export function monthOf(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`
}
