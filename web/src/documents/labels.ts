/** Labels, query keys and formatting of the documents module. */
import type { Schemas } from '../api/client.ts'

export type Category = Schemas['DocumentCategory']
export type Visibility = Schemas['DocumentVisibility']

export const categoryLabels: Record<Category, string> = {
  contract: 'Avtal',
  certificate: 'Intyg',
  review: 'Samtal',
  other: 'Övrigt',
}

export const visibilityLabels: Record<Visibility, string> = {
  person: 'Personen och HR',
  manager: 'Personen, chefer och HR',
  hr: 'Endast HR',
}

/** Query keys of the documents module. */
export const documentKeys = {
  all: ['documents'] as const,
  list: (personId?: string) => ['documents', 'list', personId ?? ''] as const,
  people: ['documents', 'people'] as const,
}

export function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} kB`
  return `${(bytes / 1024 / 1024).toFixed(1).replace('.', ',')} MB`
}
