import { createMemoryHistory } from '@tanstack/react-router'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { expect, test } from 'vitest'
import { createApiClient } from '../api/client.ts'
import { App } from '../App.tsx'

const me = { id: 'u1', email: 'ada@example.com', name: 'Ada Lovelace', avatarUrl: '', admin: false, hr: false }
const review = {
  id: 'r1',
  personId: 'p1',
  personName: 'Ada Lovelace',
  holderName: 'Bo Chef',
  kind: 'development',
  status: 'planned',
  scheduledAt: '2027-01-20T09:00:00Z',
  goalCount: 1,
  updatedAt: '2026-12-15T10:00:00Z',
  preparation: '',
  notes: 'Bra år',
  canManage: false,
  canPrepare: true,
  goals: [{ id: 'g1', personId: 'p1', title: 'Leda ett projekt', description: '', status: 'open', progress: '', updatedAt: '2026-12-15T10:00:00Z' }],
}

function setup(path: string, routes: Record<string, unknown>) {
  const sent: { method: string; path: string; body: string }[] = []
  const fetch = async (req: RequestInfo | URL) => {
    const r = req as Request
    const p = new URL(r.url).pathname.replace('/api/v1', '')
    if (r.method !== 'GET') {
      sent.push({ method: r.method, path: p, body: await r.text() })
      return new Response(JSON.stringify(routes[p]), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
    if (!(p in routes)) return new Response(JSON.stringify({ error: { code: 'not_found', message: 'no' } }), { status: 404 })
    return new Response(JSON.stringify(routes[p]), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  const api = createApiClient({ baseUrl: 'http://test/api/v1', fetch: fetch as typeof globalThis.fetch })
  render(<App history={createMemoryHistory({ initialEntries: [path] })} api={api} />)
  return sent
}

const base = { '/auth/config': { localAccounts: true, providers: [] }, '/me': me, '/meta': { name: 'TootitHR', version: 'dev' } }

test('the person prepares and never sees the managers notes', async () => {
  const sent = setup('/reviews/r1', { ...base, '/reviews/r1': review })
  expect(await screen.findByRole('heading', { name: 'Medarbetarsamtal med Ada Lovelace' })).toBeInTheDocument()
  expect(screen.queryByText('Chefens anteckningar')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Ta bort' })).not.toBeInTheDocument()
  expect(screen.getByText('Bra år')).toBeInTheDocument()
  expect(screen.getByText('Leda ett projekt')).toBeInTheDocument()
  fireEvent.change(screen.getByRole('textbox', { name: 'Förberedelse' }), { target: { value: 'Vill leda mer' } })
  fireEvent.click(screen.getByRole('button', { name: 'Spara' }))
  await waitFor(() => expect(sent).toHaveLength(1))
  expect(sent[0]).toEqual({ method: 'PATCH', path: '/reviews/r1', body: '{"preparation":"Vill leda mer"}' })
})

test('a manager writes notes and plans reviews', async () => {
  setup('/reviews/r1', { ...base, '/reviews/r1': { ...review, canManage: true, canPrepare: false, managerNotes: 'Löneläge lågt' } })
  expect(await screen.findByRole('textbox', { name: 'Chefens anteckningar' })).toHaveValue('Löneläge lågt')
  expect(screen.getByRole('textbox', { name: 'Anteckningar' })).toHaveValue('Bra år')
  expect(screen.queryByRole('textbox', { name: 'Förberedelse' })).not.toBeInTheDocument()
})

test('lists reviews and offers planning to managers', async () => {
  setup('/reviews', {
    ...base,
    '/reviews': { reviews: [review] },
    '/reviews/people': { people: [{ id: 'p2', name: 'Bob Builder', email: 'bob@example.com', self: false }] },
    '/goals': { goals: review.goals },
  })
  expect(await screen.findByText('Medarbetarsamtal med Ada Lovelace')).toBeInTheDocument()
  expect(await screen.findByRole('button', { name: 'Planera' })).toBeInTheDocument()
  expect(await screen.findByText('Mina mål')).toBeInTheDocument()
})
