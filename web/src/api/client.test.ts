import { describe, expect, it, vi } from 'vitest'
import { ApiError, CSRF_HEADER, createApiClient, throwIfError } from './client.ts'

function json(status: number, body: unknown) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

describe('api client', () => {
  it('calls /api/v1 and returns typed data', async () => {
    const fetch = vi.fn(async (_req: RequestInfo | URL) => json(200, { name: 'TootitHR', version: '1.0.0' }))
    const api = createApiClient({ baseUrl: 'http://test/api/v1', fetch })
    const meta = throwIfError(await api.GET('/meta'))
    expect(meta.name).toBe('TootitHR')
    const req = fetch.mock.calls[0][0] as Request
    expect(req.url).toBe('http://test/api/v1/meta')
    expect(req.headers.get(CSRF_HEADER)).toBeNull()
  })

  it('sends the CSRF header on state-changing requests', async () => {
    const fetch = vi.fn(async (_req: RequestInfo | URL) => new Response(null, { status: 204 }))
    const api = createApiClient({ baseUrl: 'http://test/api/v1', fetch })
    await api.POST('/auth/logout')
    expect((fetch.mock.calls[0][0] as Request).headers.get(CSRF_HEADER)).toBe('1')
  })

  it('turns error bodies into ApiError', async () => {
    const fetch = vi.fn(async () =>
      json(404, { error: { code: 'not_found', message: 'no such file', requestId: 'r1' } }),
    )
    const api = createApiClient({ baseUrl: 'http://test/api/v1', fetch })
    const result = await api.GET('/me')
    expect(() => throwIfError(result)).toThrow(ApiError)
    try {
      throwIfError(result)
    } catch (e) {
      const err = e as ApiError
      expect([err.status, err.code, err.message, err.requestId]).toEqual([404, 'not_found', 'no such file', 'r1'])
    }
  })
})
