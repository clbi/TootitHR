/**
 * Shared data access for the web app: the API client from context (tests
 * pass one with a fake fetch), query keys of the platform, the signed-in
 * person and error messages in Swedish.
 */
import { useQuery } from '@tanstack/react-query'
import { createContext, useContext } from 'react'
import { api as defaultApi, ApiError, throwIfError, type Schemas } from '../api/client.ts'

export type ApiClient = typeof defaultApi
export type Me = Schemas['Me']

export const ApiContext = createContext<ApiClient>(defaultApi)

export function useApi(): ApiClient {
  return useContext(ApiContext)
}

/** Query keys of the platform, so mutations know what to refresh. */
export const keys = {
  me: ['me'] as const,
  authConfig: ['auth-config'] as const,
  users: ['users'] as const,
  meta: ['meta'] as const,
}

/** The signed-in person; null when nobody is signed in. */
export function useMe() {
  const client = useApi()
  return useQuery({
    queryKey: keys.me,
    queryFn: async (): Promise<Me | null> => {
      const res = await client.GET('/me')
      if (res.response.status === 401) return null
      return throwIfError(res)
    },
    retry: false,
  })
}

/** The signed-in person, for pages inside the layout (which waits for it). */
export function useCurrentUser(): Me {
  const me = useMe().data
  if (!me) throw new Error('useCurrentUser outside the signed-in layout')
  return me
}

export function useAuthConfig() {
  const client = useApi()
  return useQuery({ queryKey: keys.authConfig, queryFn: async () => throwIfError(await client.GET('/auth/config')) })
}

const messages: Record<string, string> = {
  network: 'Servern svarar inte. Kontrollera anslutningen och försök igen.',
  unauthorized: 'Du är inte inloggad.',
  forbidden: 'Du har inte behörighet att göra det här.',
  not_found: 'Finns inte, eller så har du inte behörighet att se det.',
  rate_limited: 'För många försök. Vänta en stund och försök igen.',
  internal: 'Något gick fel på servern. Försök igen.',
}

/** A message for people; API messages are shown as they are when there is no Swedish one. */
export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === 'invalid' || err.code === 'bad_request' || err.code === 'conflict') return err.message
    return messages[err.code] ?? err.message
  }
  return err instanceof Error ? err.message : 'Något gick fel'
}
