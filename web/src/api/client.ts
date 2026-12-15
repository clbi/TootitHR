// Typed client for the TootitHR REST API (/api/v1).
//
// Types come from internal/apispec/openapi.yaml through `npm run gen:api`,
// which writes schema.gen.ts; never edit that file by hand. Use the client
// with paths and bodies checked by TypeScript:
//
//   const { data, error } = await api.GET('/files/{fileId}', {
//     params: { path: { fileId } },
//   })
//
// Errors come back as `error` with the API's error body; throwIfError turns
// them into an ApiError for code that prefers exceptions (TanStack Query).
import createClient, { type Middleware } from 'openapi-fetch'
import type { components, paths } from './schema.gen.ts'

export type Schemas = components['schemas']
export type ApiErrorBody = Schemas['ErrorResponse']
export type ErrorCode = Schemas['Error']['code']

/** Header that state-changing requests with the session cookie must send. */
export const CSRF_HEADER = 'X-TootitHR-CSRF'

const unsafeMethods = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])

const csrf: Middleware = {
  onRequest({ request }) {
    if (unsafeMethods.has(request.method)) request.headers.set(CSRF_HEADER, '1')
    return request
  },
}

/** Creates an API client; tests pass their own fetch. */
export function createApiClient(options: { baseUrl?: string; fetch?: typeof fetch } = {}) {
  const client = createClient<paths>({
    baseUrl: options.baseUrl ?? '/api/v1',
    credentials: 'same-origin',
    fetch: options.fetch,
  })
  client.use(csrf)
  return client
}

/** The app's shared client. */
export const api = createApiClient()

/** An API error with its stable code, status and request ID. */
export class ApiError extends Error {
  readonly code: ErrorCode | 'network'
  readonly status: number
  readonly requestId?: string
  readonly field?: string

  constructor(status: number, body: ApiErrorBody | undefined) {
    super(body?.error.message ?? `request failed with status ${status}`)
    this.name = 'ApiError'
    this.status = status
    this.code = body?.error.code ?? (status === 0 ? 'network' : 'internal')
    this.requestId = body?.error.requestId
    this.field = body?.error.field
  }
}

/**
 * Returns `data`, or throws an ApiError for an error response.
 *
 *   const file = throwIfError(await api.GET('/files/{fileId}', { params }))
 */
export function throwIfError<T>(result: { data?: T; error?: unknown; response: Response }): T {
  if (result.error !== undefined || !result.response.ok) {
    throw new ApiError(result.response.status, isErrorBody(result.error) ? result.error : undefined)
  }
  return result.data as T
}

function isErrorBody(v: unknown): v is ApiErrorBody {
  return typeof v === 'object' && v !== null && 'error' in v && typeof (v as ApiErrorBody).error?.code === 'string'
}
