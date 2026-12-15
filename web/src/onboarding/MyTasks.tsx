import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { throwIfError } from '../api/client.ts'
import { errorMessage, useApi } from '../lib/api.ts'
import { Card, Empty, ErrorText, Loading, PageHeader } from '../ui/ui.tsx'
import { assigneeText, kindLabel, onboardingKeys, type MyTask } from './api.ts'
import { DueDate } from './DueDate.tsx'

/** The signed-in person's open on- and offboarding tasks. */
export function MyTasks() {
  const client = useApi()
  const tasks = useQuery({ queryKey: onboardingKeys.myTasks, queryFn: async () => throwIfError(await client.GET('/onboarding/my-tasks')) })
  return (
    <div className="max-w-4xl">
      <PageHeader title="Mina uppgifter" description="Uppgifter i on- och offboarding som du ska göra. Du får en påminnelse via e-post när en uppgift snart ska vara klar." />
      <Card>
        {tasks.isPending && <Loading />}
        <ErrorText error={tasks.error} />
        {tasks.data?.length === 0 && <Empty>Du har inga öppna uppgifter.</Empty>}
        {!!tasks.data?.length && (
          <ul className="-my-2 divide-y divide-slate-200">
            {tasks.data.map((t) => (
              <MyTaskRow key={t.id} task={t} />
            ))}
          </ul>
        )}
      </Card>
    </div>
  )
}

function MyTaskRow({ task }: { task: MyTask }) {
  const client = useApi()
  const qc = useQueryClient()
  const tick = useMutation({
    mutationFn: async () => throwIfError(await client.PATCH('/onboarding/tasks/{taskId}', { params: { path: { taskId: task.id } }, body: { done: true } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: onboardingKeys.all }),
  })
  return (
    <li className="flex items-start gap-3 py-3 text-sm">
      <input
        type="checkbox"
        className="mt-0.5 size-4 accent-brand-600"
        aria-label={`Klar: ${task.title}`}
        disabled={tick.isPending}
        checked={tick.isSuccess}
        onChange={() => tick.mutate()}
      />
      <div className="min-w-0 flex-1">
        <div className="font-medium">{task.title}</div>
        {task.description && <p className="mt-0.5 whitespace-pre-line text-slate-600">{task.description}</p>}
        <div className="mt-1 text-slate-500">
          {kindLabel[task.kind]} för{' '}
          <Link to="/onboarding/checklists/$checklistId" params={{ checklistId: task.checklistId }} className="text-brand-700 hover:underline">
            {task.person.name}
          </Link>{' '}
          · {task.checklistName}
          {task.assigneeRole !== 'person' && task.assigneeRole !== 'other' && <> · {assigneeText(task.assigneeRole)}</>}
        </div>
        {tick.error && <p className="mt-1 text-red-600">{errorMessage(tick.error)}</p>}
      </div>
      <DueDate date={task.dueDate} />
    </li>
  )
}
