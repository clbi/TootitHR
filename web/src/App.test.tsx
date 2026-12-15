import { createMemoryHistory } from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import { expect, test } from 'vitest'
import { createApiClient } from './api/client.ts'
import { App } from './App.tsx'

/** An API client whose fetch answers from a table of paths. */
function fakeApi(routes: Record<string, unknown>) {
  const fetch = async (req: RequestInfo | URL) => {
    const url = new URL((req as Request).url)
    const path = url.pathname.replace('/api/v1', '')
    if (!(path in routes)) {
      return new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'sign in' } }), { status: 401 })
    }
    return new Response(JSON.stringify(routes[path]), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  return createApiClient({ baseUrl: 'http://test/api/v1', fetch: fetch as typeof globalThis.fetch })
}

function renderAt(path: string, routes: Record<string, unknown>) {
  return render(<App history={createMemoryHistory({ initialEntries: [path] })} api={fakeApi(routes)} />)
}

const config = { localAccounts: true, providers: [{ id: 'entra', name: 'Microsoft', loginUrl: '/auth/login/entra' }] }
const me = { id: '1', email: 'ada@example.com', name: 'Ada Lovelace', avatarUrl: '', admin: true, hr: false }

test('shows the sign-in page to someone who is not signed in', async () => {
  renderAt('/', { '/auth/config': config })
  expect(await screen.findByRole('heading', { name: 'Logga in' })).toBeInTheDocument()
  expect(await screen.findByRole('link', { name: 'Logga in med Microsoft' })).toHaveAttribute('href', '/auth/login/entra')
  expect(screen.getByLabelText('Lösenord')).toBeInTheDocument()
})

test('greets a signed-in admin and shows the admin menu', async () => {
  renderAt('/', { '/auth/config': config, '/me': me, '/meta': { name: 'TootitHR', version: 'dev' } })
  expect(await screen.findByRole('heading', { name: 'Hej Ada!' })).toBeInTheDocument()
  const admin = screen.getByRole('navigation', { name: 'Administration' })
  expect(admin).toHaveTextContent('Användare')
  expect(admin).toHaveTextContent('Backup')
})

test('hides admin pages from someone who is neither admin nor HR', async () => {
  renderAt('/', { '/auth/config': config, '/me': { ...me, admin: false }, '/meta': { name: 'TootitHR', version: 'dev' } })
  await screen.findByRole('heading', { name: 'Hej Ada!' })
  expect(screen.queryByRole('navigation', { name: 'Administration' })).not.toBeInTheDocument()
})
