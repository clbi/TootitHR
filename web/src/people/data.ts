/** Data access and labels of the person register. */
import { useQuery } from '@tanstack/react-query'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'

export type Person = Schemas['Person']
export type PersonInput = Schemas['PersonInput']
export type OrgUnit = Schemas['OrgUnit']
export type EmploymentType = Schemas['EmploymentType']

export const peopleKeys = {
  all: ['people'] as const,
  list: ['people', 'list'] as const,
  me: ['people', 'me'] as const,
  person: (id: string) => ['people', 'person', id] as const,
  units: ['org-units'] as const,
}

export const employmentTypes: Record<EmploymentType, string> = {
  permanent: 'Tillsvidare',
  fixed_term: 'Visstid',
  probation: 'Provanställning',
  hourly: 'Timanställd',
  consultant: 'Konsult',
}

export const statusLabels: Record<Person['status'], string> = {
  current: 'Aktiv',
  upcoming: 'Börjar snart',
  former: 'Slutat',
}

export function usePeople() {
  const client = useApi()
  return useQuery({ queryKey: peopleKeys.list, queryFn: async () => throwIfError(await client.GET('/people')).people })
}

export function useOrgUnits() {
  const client = useApi()
  return useQuery({ queryKey: peopleKeys.units, queryFn: async () => throwIfError(await client.GET('/org-units')).units })
}

export function usePerson(id: string) {
  const client = useApi()
  return useQuery({
    queryKey: peopleKeys.person(id),
    queryFn: async () => throwIfError(await client.GET('/people/{personId}', { params: { path: { personId: id } } })),
  })
}

/** The signed-in user's own record; null when they are not in the register. */
export function useMyPerson() {
  const client = useApi()
  return useQuery({
    queryKey: peopleKeys.me,
    queryFn: async (): Promise<Person | null> => {
      const res = await client.GET('/people/me')
      if (res.response.status === 404) return null
      return throwIfError(res)
    },
  })
}

/** Units in tree order, each with its depth, for select lists and the tree. */
export function unitTree(units: OrgUnit[]): { unit: OrgUnit; depth: number }[] {
  const children = new Map<string | null, OrgUnit[]>()
  const ids = new Set(units.map((u) => u.id))
  for (const u of units) {
    const parent = u.parentId && ids.has(u.parentId) ? u.parentId : null
    children.set(parent, [...(children.get(parent) ?? []), u])
  }
  const out: { unit: OrgUnit; depth: number }[] = []
  const walk = (parent: string | null, depth: number) => {
    for (const u of (children.get(parent) ?? []).sort((a, b) => a.name.localeCompare(b.name, 'sv'))) {
      out.push({ unit: u, depth })
      walk(u.id, depth + 1)
    }
  }
  walk(null, 0)
  return out
}

/** Initials for an avatar. */
export function initials(name: string) {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  return ((parts[0]?.[0] ?? '') + (parts.length > 1 ? parts[parts.length - 1][0] : '')).toUpperCase() || '?'
}
