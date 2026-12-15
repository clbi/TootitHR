import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { throwIfError } from '../api/client.ts'
import { keys, useApi, useAuthConfig } from '../lib/api.ts'
import { AppLogo } from '../ui/AppLogo.tsx'
import { Button, ErrorText, Field, Input } from '../ui/ui.tsx'

const providerErrors: Record<string, string> = {
  expired: 'Inloggningen tog för lång tid. Försök igen.',
  disabled: 'Ditt konto är avstängt. Kontakta en administratör.',
  provider_unavailable: 'Identitetsleverantören gick inte att nå.',
  provider_error: 'Identitetsleverantören avvisade inloggningen.',
  email_unverified: 'Identitetsleverantören har inte verifierat din e-postadress.',
  account_linked: 'E-postadressen loggar redan in på ett annat sätt. Använd det, eller fråga en administratör.',
  no_account: 'Det finns inget konto för dig. Be HR eller en administratör att bjuda in dig.',
}

/** Sign-in page: email and password, and the configured identity providers. */
export function SignIn() {
  const config = useAuthConfig()
  const client = useApi()
  const qc = useQueryClient()
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const login = useMutation({
    mutationFn: async () => throwIfError(await client.POST('/auth/login', { body: { email, password } })),
    onSuccess: (me) => qc.setQueryData(keys.me, me),
  })
  const local = config.data?.localAccounts ?? true
  const providerError = new URLSearchParams(window.location.search).get('error')
  return (
    <main className="flex min-h-dvh items-center justify-center p-6">
      <div className="w-full max-w-sm rounded-xl border border-slate-200 bg-white p-8 shadow-sm">
        <AppLogo size="lg" />
        <h1 className="mt-6 text-xl font-semibold tracking-tight">Logga in</h1>
        {providerError && (
          <p role="alert" className="mt-3 rounded-md bg-red-50 px-3 py-2 text-sm text-red-700">
            {providerErrors[providerError] ?? 'Inloggningen misslyckades. Försök igen.'}
          </p>
        )}
        {(config.data?.providers ?? []).map((p) => (
          <a
            key={p.id}
            href={p.loginUrl}
            className="mt-6 flex w-full items-center justify-center rounded-md border border-slate-300 px-4 py-2 text-sm font-medium hover:bg-slate-50"
          >
            Logga in med {p.name}
          </a>
        ))}
        {local && (config.data?.providers.length ?? 0) > 0 && <p className="py-3 text-center text-xs text-slate-500">eller</p>}
        {local && (
          <form
            className="mt-4 flex flex-col gap-3"
            onSubmit={(e) => {
              e.preventDefault()
              login.mutate()
            }}
          >
            <Field label="E-post">
              <Input type="email" required autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} />
            </Field>
            <Field label="Lösenord">
              <Input type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
            <ErrorText error={login.error} />
            <Button type="submit" disabled={login.isPending} className="mt-1">
              Logga in
            </Button>
          </form>
        )}
      </div>
    </main>
  )
}
