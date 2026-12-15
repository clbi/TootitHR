import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { throwIfError } from '../api/client.ts'
import { keys, useApi } from '../lib/api.ts'
import { AppLogo } from '../ui/AppLogo.tsx'
import { Button, ErrorText, Field, Input } from '../ui/ui.tsx'

/** The token of an invitation or reset link: /set-password#token=… */
function tokenFromHash(hash: string): string {
  return new URLSearchParams(hash.replace(/^#/, '')).get('token') ?? ''
}

/** Sets a password from an invitation or reset link, then signs in. */
export function SetPassword() {
  const client = useApi()
  const qc = useQueryClient()
  const [token] = useState(() => tokenFromHash(window.location.hash))
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const set = useMutation({
    mutationFn: async () => throwIfError(await client.POST('/auth/password', { body: { token, password } })),
    onSuccess: (me) => qc.setQueryData(keys.me, me),
  })
  const mismatch = repeat !== '' && repeat !== password
  return (
    <main className="flex min-h-dvh items-center justify-center p-6">
      <div className="w-full max-w-sm rounded-xl border border-slate-200 bg-white p-8 shadow-sm">
        <AppLogo size="lg" />
        <h1 className="mt-6 text-xl font-semibold tracking-tight">Välj lösenord</h1>
        {set.isSuccess ? (
          <p className="mt-4 text-sm">
            Ditt lösenord är sparat.{' '}
            <Link to="/" className="text-brand-700 underline">
              Till startsidan
            </Link>
          </p>
        ) : !token ? (
          <p role="alert" className="mt-4 text-sm text-red-600">
            Länken saknar kod. Be om en ny inbjudan.
          </p>
        ) : (
          <form
            className="mt-4 flex flex-col gap-3"
            onSubmit={(e) => {
              e.preventDefault()
              if (!mismatch) set.mutate()
            }}
          >
            <Field label="Nytt lösenord (minst 12 tecken)">
              <Input type="password" required minLength={12} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
            <Field label="Upprepa lösenordet">
              <Input type="password" required autoComplete="new-password" value={repeat} onChange={(e) => setRepeat(e.target.value)} />
            </Field>
            {mismatch ? <p role="alert" className="text-sm text-red-600">Lösenorden är olika.</p> : <ErrorText error={set.error} />}
            <Button type="submit" disabled={set.isPending || mismatch}>
              Spara lösenord
            </Button>
          </form>
        )}
      </div>
    </main>
  )
}
