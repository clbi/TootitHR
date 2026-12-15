import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi, useAuthConfig, useCurrentUser } from '../lib/api.ts'
import { Badge, Button, Card, ErrorText, Field, Input, PageHeader } from '../ui/ui.tsx'

/** The signed-in person's account: who they are and their password. */
export function Account() {
  const me = useCurrentUser()
  const config = useAuthConfig()
  return (
    <div className="max-w-2xl space-y-6">
      <PageHeader title="Mitt konto" />
      <Card title="Konto">
        <dl className="grid grid-cols-[8rem_1fr] gap-y-2 text-sm">
          <dt className="text-slate-500">Namn</dt>
          <dd>{me.name || '–'}</dd>
          <dt className="text-slate-500">E-post</dt>
          <dd>{me.email}</dd>
          <dt className="text-slate-500">Roller</dt>
          <dd className="flex gap-1">
            {me.admin && <Badge tone="brand">Administratör</Badge>}
            {me.hr && <Badge tone="brand">HR</Badge>}
            {!me.admin && !me.hr && <Badge>Medarbetare</Badge>}
          </dd>
        </dl>
      </Card>
      {config.data?.localAccounts && <ChangePassword />}
    </div>
  )
}

function ChangePassword() {
  const client = useApi()
  const [currentPassword, setCurrent] = useState('')
  const [newPassword, setNew] = useState('')
  const change = useMutation({
    mutationFn: async () => {
      const res = await client.PUT('/auth/password', { body: { currentPassword, newPassword } })
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: () => {
      setCurrent('')
      setNew('')
    },
  })
  return (
    <Card title="Byt lösenord">
      <form
        className="flex flex-col gap-3 sm:max-w-sm"
        onSubmit={(e) => {
          e.preventDefault()
          change.mutate()
        }}
      >
        <Field label="Nuvarande lösenord">
          <Input type="password" required autoComplete="current-password" value={currentPassword} onChange={(e) => setCurrent(e.target.value)} />
        </Field>
        <Field label="Nytt lösenord (minst 12 tecken)">
          <Input type="password" required minLength={12} autoComplete="new-password" value={newPassword} onChange={(e) => setNew(e.target.value)} />
        </Field>
        <ErrorText error={change.error} />
        {change.isSuccess && <p className="text-sm text-green-700">Lösenordet är bytt. Andra inloggningar har loggats ut.</p>}
        <div>
          <Button type="submit" disabled={change.isPending}>
            Byt lösenord
          </Button>
        </div>
      </form>
    </Card>
  )
}
