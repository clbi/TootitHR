import { createMemoryHistory } from '@tanstack/react-router'
import { render, screen, within } from '@testing-library/react'
import { expect, test } from 'vitest'
import { createApiClient } from '../api/client.ts'
import { App } from '../App.tsx'
import { exportUrl } from './api.ts'

type Answer = { status: number; body: unknown }

function fakeApi(routes: Record<string, unknown | Answer>) {
  const fetch = async (req: RequestInfo | URL) => {
    const path = new URL((req as Request).url).pathname.replace('/api/v1', '')
    if (!(path in routes)) return new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'sign in' } }), { status: 401 })
    const r = routes[path] as Answer
    const answer = r && typeof r === 'object' && 'status' in r ? r : { status: 200, body: routes[path] }
    return new Response(JSON.stringify(answer.body), { status: answer.status, headers: { 'Content-Type': 'application/json' } })
  }
  return createApiClient({ baseUrl: 'http://test/api/v1', fetch: fetch as typeof globalThis.fetch })
}

const me = { id: '1', email: 'ada@example.com', name: 'Ada Lovelace', avatarUrl: '', admin: false, hr: true }
const base = { '/auth/config': { localAccounts: true, providers: [] }, '/meta': { name: 'TootitHR', version: 'dev' } }
const headcount = {
  asOf: '2026-12-15',
  scope: 'company',
  total: 182,
  employees: 160,
  consultants: 22,
  byEmploymentType: [{ key: 'permanent', label: 'Tillsvidare', count: 150 }],
  byUnit: [{ key: 'u1', label: 'Utveckling', count: 90 }],
  joined12m: 20,
  left12m: 11,
  turnoverPercent: 7.1,
  upcomingStarts: [{ personId: 'p1', name: 'Bo Ek', title: 'Utvecklare', unit: 'Utveckling', date: '2026-12-20' }],
  upcomingEnds: [],
}
const absence = {
  from: '2026-01-01',
  to: '2026-12-15',
  scope: 'company',
  workDays: 236,
  byKind: [{ kind: 'sick', label: 'Sjukfrånvaro', days: 812.5, people: 90, periods: 300 }],
  sickPercent: 2.4,
  availableDays: 34000,
  sickByUnit: [{ key: 'u1', label: 'Utveckling', employees: 80, sickDays: 400, sickPercent: 2.1, availableDays: 18000 }],
  followUp: [{ personId: 'p3', name: 'Di Ox', unit: 'Sälj', periods: 7 }],
  absentToday: 12,
}
const forbidden = { status: 403, body: { error: { code: 'forbidden', message: 'no' } } }
const colleagues = { people: [{ personId: 'p2', name: 'Cy Al', title: 'Säljare', unit: 'Sälj', date: '2026-12-01' }] }

function renderAt(path: string, routes: Record<string, unknown>) {
  return render(<App history={createMemoryHistory({ initialEntries: [path] })} api={fakeApi({ ...base, ...routes })} />)
}

test('the start page shows head count to HR and new colleagues to everyone', async () => {
  renderAt('/', { '/me': me, '/reports/headcount': headcount, '/reports/new-colleagues': colleagues, '/reports/absence': absence })
  expect(await screen.findByRole('region', { name: 'Frånvaro' })).toHaveTextContent('2,4 %')
  const staff = await screen.findByRole('region', { name: 'Personal' })
  expect(within(staff).getByText('182')).toBeInTheDocument()
  expect(staff).toHaveTextContent('1 börjar, 0 slutar')
  expect(await screen.findByRole('region', { name: 'Nya kollegor' })).toHaveTextContent('Cy Al')
})

test('someone who is neither HR nor manager sees no head count card', async () => {
  renderAt('/', { '/me': { ...me, hr: false }, '/reports/headcount': forbidden, '/reports/new-colleagues': { people: [] }, '/reports/absence': forbidden })
  expect(await screen.findByText('Ingen har börjat den senaste månaden.')).toBeInTheDocument()
  expect(screen.queryByRole('region', { name: 'Personal' })).not.toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Rapporter' })).not.toBeInTheDocument()
})

test('the reports page shows statistics and the payroll export to HR', async () => {
  renderAt('/reports', { '/me': me, '/reports/headcount': headcount, '/reports/absence': absence })
  expect(await screen.findByText('7,1 %')).toBeInTheDocument()
  expect(screen.getByRole('region', { name: 'Börjar inom 30 dagar' })).toHaveTextContent('Bo Ek')
  expect(await screen.findByRole('region', { name: 'Att följa upp' })).toHaveTextContent('Di OxSälj7 sjukperioder')
  expect(screen.getByRole('region', { name: 'Per frånvarotyp' })).toHaveTextContent('812,5')
  expect(screen.getByRole('link', { name: 'Personallista' }).getAttribute('href')).toMatch(/^\/api\/v1\/reports\/staff-export\?month=\d{4}-\d{2}&format=xlsx$/)
  expect(screen.getByRole('link', { name: 'Frånvarolista' }).getAttribute('href')).toMatch(/^\/api\/v1\/reports\/absence-export\?/)
})

test('exportUrl', () => {
  expect(exportUrl('staff', '2026-12', 'csv', true)).toBe('/api/v1/reports/staff-export?month=2026-12&format=csv&consultants=true')
})
