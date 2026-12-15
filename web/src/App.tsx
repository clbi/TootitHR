import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider, type RouterHistory } from '@tanstack/react-router'
import { useState } from 'react'
import { api as defaultApi } from './api/client.ts'
import { ApiContext, type ApiClient } from './lib/api.ts'
import { createAppRouter } from './router.tsx'

export function App({ history, api = defaultApi }: { history?: RouterHistory; api?: ApiClient }) {
  const [router] = useState(() => createAppRouter(history))
  const [queryClient] = useState(() => new QueryClient({ defaultOptions: { queries: { staleTime: 10_000, retry: 1 } } }))
  return (
    <ApiContext.Provider value={api}>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </ApiContext.Provider>
  )
}
