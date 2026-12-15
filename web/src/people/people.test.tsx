import { createMemoryHistory } from '@tanstack/react-router'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { expect, test } from 'vitest'
import { createApiClient } from '../api/client.ts'
import { App } from '../App.tsx'
import type { OrgUnit, Person } from './data.ts'

type Call = { method: string; path: string; body: unknown }

/** An API client whose fetch answers "METHOD /path" or "/path" (GET) from a table, and records calls. */
function fakeApi(routes: Record<string, unknown>, calls: Call[] = []) {
  const fetch = async (req: RequestInfo | URL) => {
    const r = req as Request
    const path = new URL(r.url).pathname.replace('/api/v1', '')
    const body = r.method === 'GET' || r.headers.get('Content-Type') === 'application/octet-stream' ? undefined : await r.text().then((t) => (t ? JSON.parse(t) : undefined))
    calls.push({ method: r.method, path, body })
    const key = r.method === 'GET' && path in routes ? path : `${r.method} ${path}`
    if (!(key in routes)) {
      return new Response(JSON.stringify({ error: { code: 'not_found', message: 'no' } }), { status: 404 })
    }
    return new Response(JSON.stringify(routes[key]), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  return createApiClient({ baseUrl: 'http://test/api/v1', fetch: fetch as typeof globalThis.fetch })
}

const me = { id: 'u1', email: 'ada@example.com', name: 'Ada Lovelace', avatarUrl: '', admin: false, hr: false }
const base = { '/auth/config': { localAccounts: true, providers: [] }, '/meta': { name: 'TootitHR', version: 'dev' } }

const person = (p: Partial<Person>): Person => ({
  id: 'p1',
  email: 'ada@example.com',
  firstName: 'Ada',
  lastName: 'Lovelace',
  name: 'Ada Lovelace',
  title: 'Utvecklare',
  employmentType: 'permanent',
  orgUnitId: 'o1',
  orgUnitName: 'Utveckling',
  managerId: null,
  managerName: '',
  workPhone: '08-123',
  location: 'Stockholm',
  status: 'current',
  access: 'directory',
  ...p,
})

const ada = person({})
const bob = person({ id: 'p2', email: 'bob@example.com', firstName: 'Bob', lastName: 'Konsult', name: 'Bob Konsult', title: 'Arkitekt', employmentType: 'consultant', orgUnitId: null, orgUnitName: '', managerId: 'p1', managerName: 'Ada Lovelace' })
const unit: OrgUnit = { id: 'o1', name: 'Utveckling', parentId: null, headId: 'p1', headName: 'Ada Lovelace', peopleCount: 1 }

function renderAt(path: string, routes: Record<string, unknown>, calls?: Call[]) {
  return render(<App history={createMemoryHistory({ initialEntries: [path] })} api={fakeApi({ ...base, ...routes }, calls)} />)
}

test('the directory lists and searches people', async () => {
  renderAt('/people', { '/me': me, '/people': { people: [ada, bob] }, '/org-units': { units: [unit] } })
  expect(await screen.findByRole('link', { name: 'Ada Lovelace' })).toHaveAttribute('href', '/people/p1')
  expect(screen.getByText('Konsult')).toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Ny person' })).not.toBeInTheDocument()
  fireEvent.change(screen.getByLabelText('Sök'), { target: { value: 'arkitekt' } })
  expect(screen.queryByRole('link', { name: 'Ada Lovelace' })).not.toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Bob Konsult' })).toBeInTheDocument()
})

test('HR can add a person from the directory', async () => {
  renderAt('/people', { '/me': { ...me, hr: true }, '/people': { people: [ada] }, '/org-units': { units: [] } })
  expect(await screen.findByRole('link', { name: 'Ny person' })).toHaveAttribute('href', '/people/new')
})

test('my profile shows sensitive fields and lets me change my contact details only', async () => {
  const self = {
    ...ada,
    access: 'self',
    employment: { employeeNumber: '17', company: '', startDate: '2020-01-01', endDate: null, emergencyContact: 'Lord Byron' },
    private: { personalNumber: '19811218-9876', birthDate: '1981-12-18', privateEmail: '', privatePhone: '070-1', streetAddress: '', postalCode: '', city: 'London', bankAccount: '' },
  }
  const calls: Call[] = []
  renderAt('/profile', { '/me': me, '/people/me': self, '/people': { people: [ada] }, '/org-units': { units: [unit] }, 'PATCH /people/p1': { ...self, private: { ...self.private, city: 'Paris' } } }, calls)
  expect(await screen.findByRole('heading', { name: 'Ada Lovelace' })).toBeInTheDocument()
  expect(screen.getByText('19811218-9876')).toBeInTheDocument()
  expect(screen.getByText('Lord Byron')).toBeInTheDocument()

  fireEvent.click(screen.getByRole('button', { name: 'Ändra mina uppgifter' }))
  expect(screen.queryByLabelText('Befattning')).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Personnummer')).not.toBeInTheDocument()
  fireEvent.change(screen.getByLabelText('Ort'), { target: { value: 'Paris' } })
  fireEvent.click(screen.getByRole('button', { name: 'Spara' }))
  expect(await screen.findByRole('button', { name: 'Ändra mina uppgifter' })).toBeInTheDocument()
  expect(calls.find((c) => c.method === 'PATCH')?.body).toEqual({ city: 'Paris' })
})

test('a colleague sees the directory part only', async () => {
  renderAt('/people/p2', { '/me': me, '/people/p2': bob, '/people': { people: [ada, bob] } })
  expect(await screen.findByRole('heading', { name: 'Bob Konsult' })).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Ada Lovelace' })).toHaveAttribute('href', '/people/p1')
  expect(screen.queryByText('Personuppgifter')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Ändra/ })).not.toBeInTheDocument()
})

test('the organisation shows units with their head and people', async () => {
  renderAt('/organisation', { '/me': me, '/people': { people: [ada, bob] }, '/org-units': { units: [unit] } })
  const row = await screen.findByRole('button', { name: /Utveckling/ })
  expect(row).toHaveTextContent('Chef: Ada Lovelace')
  fireEvent.click(row)
  const list = row.closest('li') as HTMLElement
  expect(within(list).getByRole('link', { name: 'Ada Lovelace' })).toBeInTheDocument()
  expect(screen.getByText('Utan avdelning (1)')).toBeInTheDocument()
  expect(screen.queryByText('Ny avdelning')).not.toBeInTheDocument()
})

test('HR imports people after checking the file', async () => {
  const preview = { applied: false, created: 1, updated: 0, unchanged: 0, failed: 0, units: ['Ekonomi'], ignoredColumns: [], rows: [{ line: 2, email: 'anna@example.com', name: 'Anna S', action: 'create', fields: ['email'] }] }
  const calls: Call[] = []
  renderAt('/people/import', { '/me': { ...me, hr: true }, 'POST /people/import': preview }, calls)
  const input = await screen.findByLabelText('Fil')
  fireEvent.change(input, { target: { files: [new File(['E-post\nanna@example.com\n'], 'p.csv', { type: 'text/csv' })] } })
  expect(await screen.findByText(/1 nya/)).toHaveTextContent('Nya avdelningar: Ekonomi')
  expect(screen.getByText('Anna S')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Importera 1 personer' }))
  await screen.findByRole('button', { name: 'Importera 1 personer' })
  const posts = calls.filter((c) => c.method === 'POST')
  expect(posts).toHaveLength(2)
})

test('HR invites a person without an account', async () => {
  const hrView = { ...ada, access: 'hr', hr: { notes: '', hasAccount: false } }
  const invitation = { linked: false, setupUrl: 'https://hr.example.com/set-password#token=abc', expiresAt: '2026-12-22T10:00:00Z', emailed: true }
  renderAt('/people/p1', { '/me': { ...me, hr: true }, '/people/p1': hrView, '/people': { people: [ada] }, 'POST /people/p1/invite': invitation })
  fireEvent.click(await screen.findByRole('button', { name: 'Bjud in' }))
  expect(await screen.findByLabelText('Länk')).toHaveValue(invitation.setupUrl)
  expect(screen.getByText(/Inbjudan är skickad till ada@example.com/)).toBeInTheDocument()
})
