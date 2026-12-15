import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { errorMessage, keys, useApi, useCurrentUser } from '../lib/api.ts'
import { Badge, Button, Card, ErrorText, Field, Input, Loading, PageHeader } from '../ui/ui.tsx'

/**
 * Accounts of the installation, and a form where an admin invites someone.
 * The invitation gives a one-time link where the person sets a password;
 * the admin passes it on. With single sign-on people need no invitation:
 * their account is made the first time they sign in.
 */
export function Users() {
  const me = useCurrentUser()
  const client = useApi()
  const users = useQuery({ queryKey: keys.users, queryFn: async () => throwIfError(await client.GET('/users', {})) })
  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader title="Användare" description="Konton som kan logga in. Administratörer sköter användare och inställningar; HR ser och ändrar alla HR-uppgifter." />
      {me.admin && <InviteForm />}
      <Card>
        {users.isPending && <Loading />}
        <ErrorText error={users.error} />
        <ul className="-my-2 divide-y divide-slate-200">
          {users.data?.map((u) => <UserRow key={u.id} user={u} manage={me.admin && u.id !== me.id} />)}
        </ul>
      </Card>
    </div>
  )
}

function UserRow({ user, manage }: { user: Schemas['User']; manage: boolean }) {
  const client = useApi()
  const qc = useQueryClient()
  const [confirming, setConfirming] = useState(false)
  const path = { params: { path: { userId: user.id } } }
  const refresh = () => void qc.invalidateQueries({ queryKey: keys.users })
  const reset = useMutation({ mutationFn: async () => throwIfError(await client.POST('/users/{userId}/password-reset', path)) })
  const remove = useMutation({
    mutationFn: async () => {
      const res = await client.DELETE('/users/{userId}', path)
      if (!res.response.ok) throwIfError(res)
    },
    onSuccess: refresh,
  })
  const update = useMutation({
    mutationFn: async (body: Schemas['UpdateUserRequest']) => throwIfError(await client.PATCH('/users/{userId}', { ...path, body })),
    onSuccess: refresh,
  })
  const error = reset.error ?? remove.error ?? update.error
  return (
    <li className="py-3 text-sm">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <span className="min-w-0 flex-1 basis-56">
          <span className="font-medium">{user.name || user.email}</span>
          <span className="ml-2 text-slate-500">{user.email}</span>
          <span className="ml-2 inline-flex gap-1">
            {user.admin && <Badge tone="brand">Administratör</Badge>}
            {user.hr && <Badge tone="green">HR</Badge>}
          </span>
        </span>
        {manage && !confirming && (
          <span className="flex flex-wrap gap-1">
            <Button variant="ghost" disabled={update.isPending} onClick={() => update.mutate({ hr: !user.hr })}>
              {user.hr ? 'Ta bort HR' : 'Gör till HR'}
            </Button>
            <Button variant="ghost" disabled={update.isPending} onClick={() => update.mutate({ admin: !user.admin })}>
              {user.admin ? 'Ta bort admin' : 'Gör till admin'}
            </Button>
            <Button variant="ghost" disabled={reset.isPending} onClick={() => reset.mutate()}>
              Återställ lösenord
            </Button>
            <Button variant="danger" onClick={() => setConfirming(true)}>
              Ta bort
            </Button>
          </span>
        )}
        {manage && confirming && (
          <span className="flex flex-wrap items-center gap-2">
            <span className="text-slate-600">Ta bort {user.name || user.email}? Personen loggas ut och kan inte logga in igen.</span>
            <Button className="bg-red-600 hover:bg-red-700" disabled={remove.isPending} onClick={() => remove.mutate()}>
              Ja, ta bort
            </Button>
            <Button variant="secondary" onClick={() => setConfirming(false)}>
              Avbryt
            </Button>
          </span>
        )}
      </div>
      {error && <p className="mt-1 text-red-600">{errorMessage(error)}</p>}
      {reset.data && <SetupLink invitation={reset.data} what="väljer ett nytt lösenord" />}
    </li>
  )
}

/** A one-time setup link with a copy button. */
export function SetupLink({ invitation, what }: { invitation: Schemas['Invitation']; what: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="mt-3 rounded-md bg-brand-50 p-3 text-sm">
      <p className="mb-2">
        Skicka länken till <span className="font-medium">{invitation.user.email}</span>, som {what} där. Den fungerar en gång och gäller till{' '}
        {new Date(invitation.expiresAt).toLocaleString('sv-SE')}.
      </p>
      <div className="flex gap-2">
        <Input readOnly aria-label="Länk" value={invitation.setupUrl} onFocus={(e) => e.target.select()} className="min-w-0 flex-1 font-mono text-xs" />
        <Button variant="secondary" onClick={() => void navigator.clipboard?.writeText(invitation.setupUrl).then(() => setCopied(true))}>
          {copied ? 'Kopierad' : 'Kopiera'}
        </Button>
      </div>
    </div>
  )
}

function InviteForm() {
  const client = useApi()
  const qc = useQueryClient()
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [admin, setAdmin] = useState(false)
  const [hr, setHR] = useState(false)
  const invite = useMutation({
    mutationFn: async (body: Schemas['InviteUserRequest']) => throwIfError(await client.POST('/users', { body })),
    onSuccess: () => {
      setEmail('')
      setName('')
      setAdmin(false)
      setHR(false)
      void qc.invalidateQueries({ queryKey: keys.users })
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    invite.mutate({ email: email.trim(), name: name.trim() || undefined, admin, hr })
  }
  return (
    <Card title="Bjud in någon">
      <form onSubmit={submit} className="flex flex-wrap items-end gap-3">
        <Field label="E-post" className="w-full sm:w-64">
          <Input type="email" required value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        <Field label="Namn" className="w-full sm:w-52">
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Frivilligt" />
        </Field>
        <label className="flex items-center gap-1.5 py-1.5 text-sm">
          <input type="checkbox" checked={hr} onChange={(e) => setHR(e.target.checked)} />
          HR
        </label>
        <label className="flex items-center gap-1.5 py-1.5 text-sm">
          <input type="checkbox" checked={admin} onChange={(e) => setAdmin(e.target.checked)} />
          Administratör
        </label>
        <Button type="submit" disabled={invite.isPending}>
          Bjud in
        </Button>
      </form>
      <div className="mt-2">
        <ErrorText error={invite.error} />
      </div>
      {invite.data && <SetupLink key={invite.data.setupUrl} invitation={invite.data} what="väljer ett lösenord" />}
    </Card>
  )
}
