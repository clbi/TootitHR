/** The onboarding module's card on the start page (see home.tsx). */
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Card, ErrorText } from '../ui/ui.tsx'
import { onboardingKeys } from './api.ts'
import { DueDate } from './DueDate.tsx'

/** The person's next on- and offboarding tasks; nothing when there are none. */
export function MyTasksCard() {
  const client = useApi()
  const tasks = useQuery({ queryKey: onboardingKeys.myTasks, queryFn: async () => throwIfError(await client.GET('/onboarding/my-tasks')) })
  if (tasks.isPending || tasks.data?.length === 0) return null
  if (tasks.error) return <Card title="Mina uppgifter"><ErrorText error={tasks.error} /></Card>
  const shown = tasks.data.slice(0, 5)
  return (
    <Card
      title="Mina uppgifter"
      actions={
        <Link to="/onboarding/my-tasks" className="text-sm text-brand-700 hover:underline">
          Alla ({tasks.data.length})
        </Link>
      }
    >
      <ul className="space-y-2 text-sm">
        {shown.map((t) => (
          <li key={t.id} className="flex items-baseline justify-between gap-3">
            <Link to="/onboarding/checklists/$checklistId" params={{ checklistId: t.checklistId }} className="min-w-0 hover:text-brand-700">
              <span className="block truncate font-medium">{t.title}</span>
              <span className="block truncate text-xs text-slate-500">{t.person.name}</span>
            </Link>
            <span className="shrink-0 text-xs">
              <DueDate date={t.dueDate} />
            </span>
          </li>
        ))}
      </ul>
    </Card>
  )
}
