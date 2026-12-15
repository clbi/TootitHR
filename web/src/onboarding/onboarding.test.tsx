import { createMemoryHistory } from '@tanstack/react-router'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { expect, test } from 'vitest'
import { createApiClient } from '../api/client.ts'
import { App } from '../App.tsx'
import { assigneeText, offsetText } from './api.ts'

type Call = { method: string; path: string; body: unknown }

/** A fake API answering by "METHOD /path" or "/path" (GET), recording calls. */
function fakeApi(routes: Record<string, unknown>, calls: Call[] = []) {
  const fetch = async (req: RequestInfo | URL) => {
    const r = req as Request
    const path = new URL(r.url).pathname.replace('/api/v1', '')
    const text = r.method === 'GET' ? '' : await r.text()
    calls.push({ method: r.method, path, body: text ? JSON.parse(text) : undefined })
    const key = r.method === 'GET' && path in routes ? path : `${r.method} ${path}`
    if (!(key in routes)) return new Response(JSON.stringify({ error: { code: 'not_found', message: 'no' } }), { status: 404 })
    return new Response(JSON.stringify(routes[key]), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  return createApiClient({ baseUrl: 'http://test/api/v1', fetch: fetch as typeof globalThis.fetch })
}

const me = { id: 'u1', email: 'boss@example.com', name: 'Bo Chef', avatarUrl: '', admin: false, hr: false }
const base = { '/auth/config': { localAccounts: true, providers: [] }, '/meta': { name: 'TootitHR', version: 'dev' }, '/me': me }

const task = {
  id: 't1',
  checklistId: 'c1',
  title: 'Beställ dator',
  description: '',
  assigneeRole: 'manager',
  assignee: { id: 'p-boss', name: 'Bo Chef' },
  dueDate: '2000-01-01',
  done: false,
  doneAt: null,
  doneByName: '',
  canTick: true,
}
const checklist = {
  id: 'c1',
  kind: 'onboarding',
  name: 'Ny medarbetare',
  anchorDate: '2000-01-10',
  person: { id: 'p-ada', name: 'Ada Ny' },
  taskCount: 1,
  doneCount: 0,
  nextDue: '2000-01-01',
  createdAt: '2000-01-01T00:00:00Z',
  canManage: true,
  tasks: [task],
}

function renderAt(path: string, routes: Record<string, unknown>, calls?: Call[]) {
  return render(<App history={createMemoryHistory({ initialEntries: [path] })} api={fakeApi({ ...base, ...routes }, calls)} />)
}

test('texts for assignees and offsets', () => {
  expect(offsetText(-5, 'onboarding')).toBe('5 dagar före startdatum')
  expect(offsetText(1, 'offboarding')).toBe('1 dag efter slutdatum')
  expect(offsetText(0, 'onboarding')).toBe('på startdatum')
  expect(assigneeText('manager', null)).toBe('Chef saknas – HR')
  expect(assigneeText('manager', 'Bo')).toBe('Bo (chef)')
})

test('my tasks lists open tasks and ticks one', async () => {
  const calls: Call[] = []
  const mine = [{ id: 't1', checklistId: 'c1', checklistName: 'Ny medarbetare', kind: 'onboarding', person: { id: 'p-ada', name: 'Ada Ny' }, title: 'Beställ dator', description: '', assigneeRole: 'manager', dueDate: '2000-01-01' }]
  renderAt('/onboarding/my-tasks', { '/onboarding/my-tasks': mine, 'PATCH /onboarding/tasks/t1': checklist }, calls)
  expect(await screen.findByText('Beställ dator')).toBeInTheDocument()
  expect(screen.getByText(/Försenad/)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('checkbox', { name: 'Klar: Beställ dator' }))
  await waitFor(() => expect(calls.find((c) => c.method === 'PATCH')?.body).toEqual({ done: true }))
})

test('a checklist shows its tasks, and a manager adds one', async () => {
  const calls: Call[] = []
  renderAt('/onboarding/checklists/c1', { '/onboarding/checklists/c1': checklist, 'POST /onboarding/checklists/c1/tasks': checklist }, calls)
  expect(await screen.findByRole('heading', { name: 'Ada Ny' })).toBeInTheDocument()
  const todo = screen.getByRole('region', { name: 'Att göra' })
  expect(within(todo).getByText('Beställ dator')).toBeInTheDocument()
  expect(within(todo).getByText('Bo Chef (chef)')).toBeInTheDocument()

  fireEvent.click(screen.getByRole('button', { name: 'Lägg till uppgift' }))
  const form = screen.getByRole('region', { name: 'Ny uppgift' })
  fireEvent.change(within(form).getByLabelText('Uppgift'), { target: { value: 'Lunch med teamet' } })
  fireEvent.click(within(form).getByRole('button', { name: 'Spara' }))
  await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({ title: 'Lunch med teamet', dueDate: '2000-01-10', assigneeRole: 'hr' }))
})

test('the start page shows my tasks', async () => {
  const mine = [{ id: 't1', checklistId: 'c1', checklistName: 'Ny medarbetare', kind: 'onboarding', person: { id: 'p-ada', name: 'Ada Ny' }, title: 'Beställ dator', description: '', assigneeRole: 'manager', dueDate: '2000-01-01' }]
  renderAt('/', { '/onboarding/my-tasks': mine })
  const card = await screen.findByRole('region', { name: 'Mina uppgifter' })
  expect(card).toHaveTextContent('Beställ dator')
  expect(card).toHaveTextContent('Ada Ny')
})
