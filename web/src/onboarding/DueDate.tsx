import { formatDate } from '../lib/format.ts'
import { Badge } from '../ui/ui.tsx'
import { today } from './api.ts'

/** A due date, marked when it is late or today. */
export function DueDate({ date, done }: { date: string; done?: boolean }) {
  const now = today()
  if (!done && date < now) return <Badge tone="red">Försenad {formatDate(date)}</Badge>
  if (!done && date === now) return <Badge tone="amber">I dag</Badge>
  return <span className="text-slate-500 tabular-nums">{formatDate(date)}</span>
}
