/** Dates and times in Swedish style. */

/** A date as YYYY-MM-DD in Swedish style, or a dash. */
export function formatDate(iso?: string | null): string {
  if (!iso) return '–'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleDateString('sv-SE')
}

export function formatDateTime(iso?: string | null): string {
  if (!iso) return '–'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString('sv-SE', { dateStyle: 'short', timeStyle: 'short' })
}
