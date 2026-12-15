import { createMemoryHistory } from '@tanstack/react-router'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { expect, test } from 'vitest'
import { createApiClient } from '../api/client.ts'
import { App } from '../App.tsx'

const me = { id: 'u1', email: 'ada@example.com', name: 'Ada Lovelace', avatarUrl: '', admin: false, hr: false }
const doc = {
  id: 'd1',
  personId: 'p1',
  personName: 'Ada Lovelace',
  category: 'contract',
  visibility: 'person',
  name: 'Anställningsavtal.pdf',
  contentType: 'application/pdf',
  size: 2048,
  uploadedByName: 'HR',
  createdAt: '2026-12-01T10:00:00Z',
  canDelete: false,
  canEdit: false,
}

function setup(people: unknown[]) {
  const requests: Request[] = []
  const routes: Record<string, unknown> = {
    '/auth/config': { localAccounts: true, providers: [] },
    '/me': me,
    '/meta': { name: 'TootitHR', version: 'dev' },
    '/documents': { documents: [doc] },
    '/documents/people': { people },
  }
  const fetch = async (req: RequestInfo | URL) => {
    const r = req as Request
    requests.push(r)
    const path = new URL(r.url).pathname.replace('/api/v1', '')
    if (r.method === 'POST') return new Response(JSON.stringify({ ...doc, id: 'd2' }), { status: 201, headers: { 'Content-Type': 'application/json' } })
    if (!(path in routes)) return new Response(JSON.stringify({ error: { code: 'not_found', message: 'no' } }), { status: 404 })
    return new Response(JSON.stringify(routes[path]), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  const api = createApiClient({ baseUrl: 'http://test/api/v1', fetch: fetch as typeof globalThis.fetch })
  render(<App history={createMemoryHistory({ initialEntries: ['/documents'] })} api={api} />)
  return requests
}

test('lists documents and uploads one for oneself', async () => {
  const requests = setup([{ id: 'p1', name: 'Ada Lovelace', email: 'ada@example.com', self: true }])
  expect(await screen.findByRole('link', { name: 'Anställningsavtal.pdf' })).toHaveAttribute('href', '/api/v1/documents/d1/content?inline=1')
  expect(screen.getAllByText('Avtal').length).toBeGreaterThan(1)
  expect(screen.queryByRole('button', { name: /Ta bort/ })).not.toBeInTheDocument()
  // Only HR can file documents for HR only.
  expect(screen.queryByRole('option', { name: 'Endast HR' })).not.toBeInTheDocument()

  // Node's File, since a request cannot read the bytes of a jsdom File.
  const nodeBuffer: string = 'node:buffer'
  const { File: NodeFile } = (await import(/* @vite-ignore */ nodeBuffer)) as { File: typeof File }
  const file = new NodeFile(['intyg'], 'intyg.pdf', { type: 'application/pdf' })
  fireEvent.change(screen.getByLabelText('Fil'), { target: { files: [file] } })
  const button = screen.getByRole('button', { name: 'Ladda upp' })
  expect(button).toBeEnabled()
  fireEvent.submit(button.closest('form')!)
  await waitFor(() => expect(requests.some((r) => r.method === 'POST')).toBe(true))
  const post = requests.find((r) => r.method === 'POST')!
  expect(new URL(post.url).pathname).toBe('/api/v1/people/p1/documents')
  expect(post.headers.get('X-TootitHR-CSRF')).toBe('1')
  const form = await post.formData()
  expect(form.get('file')).not.toBeNull()
  expect(form.get('category')).toBe('other')
  expect(form.get('visibility')).toBe('person')
})

test('a manager filing for a report does not choose visibility', async () => {
  setup([
    { id: 'p1', name: 'Ada Lovelace', email: 'ada@example.com', self: true },
    { id: 'p2', name: 'Bob Builder', email: 'bob@example.com', self: false },
  ])
  const person = await screen.findByRole('combobox', { name: 'Person' })
  fireEvent.change(person, { target: { value: 'p2' } })
  expect(screen.queryByRole('combobox', { name: 'Vem ser det' })).not.toBeInTheDocument()
  expect(screen.getByText(/ser personen, chefer och HR/)).toBeInTheDocument()
})
