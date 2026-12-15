/** Data access and labels for on- and offboarding. */
import { useQuery } from '@tanstack/react-query'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'

export type Template = Schemas['OnboardingTemplate']
export type TemplateTask = Schemas['OnboardingTemplateTask']
export type Checklist = Schemas['Checklist']
export type ChecklistTask = Schemas['ChecklistTask']
export type MyTask = Schemas['MyChecklistTask']
export type AssigneeRole = Schemas['AssigneeRole']
export type Kind = Template['kind']

export const onboardingKeys = {
  all: ['onboarding'] as const,
  templates: ['onboarding', 'templates'] as const,
  template: (id: string) => ['onboarding', 'templates', id] as const,
  checklists: (state: string) => ['onboarding', 'checklists', state] as const,
  checklist: (id: string) => ['onboarding', 'checklist', id] as const,
  myTasks: ['onboarding', 'my-tasks'] as const,
  people: (q: string) => ['onboarding', 'people', q] as const,
}

export const kindLabel: Record<Kind, string> = { onboarding: 'Onboarding', offboarding: 'Offboarding' }

export const roleLabel: Record<AssigneeRole, string> = {
  hr: 'HR',
  manager: 'Chef',
  person: 'Personen själv',
  other: 'Vald person',
}

/** Who does a task, in words. */
export function assigneeText(role: AssigneeRole, name?: string | null): string {
  if (role === 'hr') return 'HR'
  if (name) return role === 'manager' ? `${name} (chef)` : name
  return role === 'manager' ? 'Chef saknas – HR' : roleLabel[role]
}

/** "5 dagar före", "på dagen", "30 dagar efter". */
export function offsetText(days: number, kind: Kind): string {
  const anchor = kind === 'onboarding' ? 'startdatum' : 'slutdatum'
  if (days === 0) return `på ${anchor}`
  const n = Math.abs(days)
  return `${n} ${n === 1 ? 'dag' : 'dagar'} ${days < 0 ? 'före' : 'efter'} ${anchor}`
}

/** Today as YYYY-MM-DD in local time. */
export function today(): string {
  const d = new Date()
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export function useTemplates() {
  const client = useApi()
  return useQuery({ queryKey: onboardingKeys.templates, queryFn: async () => throwIfError(await client.GET('/onboarding/templates')) })
}
