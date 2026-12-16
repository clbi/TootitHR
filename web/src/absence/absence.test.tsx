import { createMemoryHistory } from '@tanstack/react-router'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { expect, test } from 'vitest'
import { createApiClient } from '../api/client.ts'
import { App } from '../App.tsx'

type Call = { method: string; path: string; body: unknown }

/** An API client answering "METHOD /path" (or "/path" for GET) from a table, recording calls. */
function fakeApi(routes: Record<string, unknown>, calls: Call[] = []) {
  const fetch = async (req: RequestInfo | URL) => {
    const r = req as Request
    const path = new URL(r.url).pathname.replace('/api/v1', '')
    const text = r.method === 'GET' ? '' : await r.text()
    calls.push({ method: r.method, path, body: text ? JSON.parse(text) : undefined })
    const key = r.method === 'GET' ? path : `${r.method} ${path}`
    if (!(key in routes)) {
      return new Response(JSON.stringify({ error: { code: 'not_found', message: 'no' } }), { status: path === '/me' ? 401 : 404 })
    }
    return new Response(JSON.stringify(routes[key]), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  return createApiClient({ baseUrl: 'http://test/api/v1', fetch: fetch as typeof globalThis.fetch })
}

const me = { id: '1', email: 'ada@example.com', name: 'Ada Lovelace', avatarUrl: '', admin: false, hr: false }
const kinds = [
  { code: 'vacation', name: 'Semester', needsApproval: true, usesVacation: true, healthRelated: false },
  { code: 'sick', name: 'Sjukfrånvaro', needsApproval: false, usesVacation: false, healthRelated: true },
]
const absence = {
  id: 'a1',
  personId: 'p1',
  personName: 'Bob Berg',
  kind: 'vacation',
  startDate: '2027-01-11',
  endDate: '2027-01-15',
  extent: 100,
  status: 'pending',
  note: 'Fjällen',
  decisionNote: '',
  decidedAt: null,
  createdAt: '2026-12-15T09:00:00Z',
  days: 5,
  canDecide: true,
  canCancel: false,
  canEnd: false,
}
const base = { '/me': me, '/meta': { name: 'TootitHR', version: 'dev' }, '/absence/kinds': kinds }

function renderAt(path: string, routes: Record<string, unknown>, calls?: Call[]) {
  return render(<App history={createMemoryHistory({ initialEntries: [path] })} api={fakeApi({ ...base, ...routes }, calls)} />)
}

test('shows the balance and sends a vacation request', async () => {
  const calls: Call[] = []
  renderAt(
    '/absence',
    {
      '/absences': { from: '2026-01-01', to: '2026-12-31', absences: [] },
      '/absence/balance': { personId: 'p', year: 2026, entitledDays: 25, carriedDays: 2, usedDays: 10.5, pendingDays: 0, remainingDays: 16.5, availableDays: 16.5, set: true },
      'POST /absences': { ...absence, status: 'pending' },
    },
    calls,
  )
  expect(await screen.findByText('16,5 dagar')).toBeInTheDocument()
  expect(screen.getByText('Ingen frånvaro registrerad i år.')).toBeInTheDocument()
  await screen.findByRole('option', { name: 'Semester' })
  fireEvent.change(screen.getByLabelText('Från och med'), { target: { value: '2027-01-11' } })
  fireEvent.change(screen.getByLabelText('Till och med'), { target: { value: '2027-01-15' } })
  fireEvent.click(screen.getByRole('button', { name: 'Skicka ansökan' }))
  expect(await screen.findByRole('status')).toHaveTextContent('skickad till din chef')
  const post = calls.find((c) => c.method === 'POST')
  expect(post?.body).toMatchObject({ kind: 'vacation', startDate: '2027-01-11', endDate: '2027-01-15', extent: 100 })
})

test('a manager approves a request', async () => {
  const calls: Call[] = []
  renderAt('/absence/approvals', { '/absence/approvals': { absences: [absence] }, 'POST /absences/a1/decision': { ...absence, status: 'approved' } }, calls)
  const row = (await screen.findByText('Bob Berg')).closest('li') as HTMLElement
  expect(row).toHaveTextContent('2027-01-11 – 2027-01-15')
  fireEvent.change(within(row).getByLabelText('Kommentar till Bob Berg'), { target: { value: 'Ok!' } })
  fireEvent.click(within(row).getByRole('button', { name: 'Godkänn' }))
  await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toEqual({ approve: true, note: 'Ok!' }))
})

test('the calendar shows who is away', async () => {
  renderAt('/absence/calendar', {
    '/absences': { from: '2026-12-01', to: '2026-12-31', absences: [{ ...absence, status: 'approved', startDate: '2000-01-03', endDate: '2100-12-31' }] },
    '/absence/holidays': [],
  })
  expect(await screen.findByRole('rowheader', { name: 'Bob Berg' })).toBeInTheDocument()
  expect(screen.getAllByTitle(/Bob Berg: Semester/).length).toBeGreaterThan(15)
})
