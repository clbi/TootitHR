import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Input, Select } from '../ui/ui.tsx'
import { onboardingKeys } from './api.ts'

/** Chooses anyone in the staff directory, with a search box. */
export function PersonPicker({ value, onChange, initialName }: { value: string; onChange: (id: string) => void; initialName?: string }) {
  const client = useApi()
  const [q, setQ] = useState('')
  const people = useQuery({
    queryKey: [...onboardingKeys.people(q), 'everyone'],
    queryFn: async () => throwIfError(await client.GET('/onboarding/people', { params: { query: { q, scope: 'everyone' } } })),
  })
  const options = people.data ?? []
  const missing = value && !options.some((p) => p.id === value)
  return (
    <span className="flex gap-2">
      <Input aria-label="Sök person" placeholder="Sök…" value={q} onChange={(e) => setQ(e.target.value)} className="w-28" />
      <Select aria-label="Person" value={value} onChange={(e) => onChange(e.target.value)} className="min-w-0 flex-1" required>
        <option value="">Välj…</option>
        {missing && <option value={value}>{initialName ?? 'Vald person'}</option>}
        {options.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name || p.email}
          </option>
        ))}
      </Select>
    </span>
  )
}
