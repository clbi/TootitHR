import { useInfiniteQuery } from '@tanstack/react-query'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Button, Card, ErrorText, Loading, PageHeader } from '../ui/ui.tsx'
import { formatDateTime } from '../lib/format.ts'

const pageSize = 50

/** The audit log: who did what, newest first. Admins and HR read it. */
export function AuditLog() {
  const client = useApi()
  const log = useInfiniteQuery({
    queryKey: ['admin', 'audit'],
    initialPageParam: 0,
    queryFn: async ({ pageParam }) =>
      throwIfError(await client.GET('/admin/audit', { params: { query: { before: pageParam || undefined, limit: pageSize } } })),
    getNextPageParam: (last) => (last.entries.length < pageSize ? undefined : last.entries[last.entries.length - 1].id),
  })
  const entries = log.data?.pages.flatMap((p) => p.entries) ?? []
  return (
    <div className="max-w-5xl space-y-6">
      <PageHeader title="Granskningslogg" description="Inloggningar, kontoändringar och varje ändring av HR-uppgifter." />
      {log.isPending && <Loading />}
      <ErrorText error={log.error} />
      {entries.length > 0 && (
        <Card>
          <div className="-mx-4 overflow-x-auto sm:-mx-5">
            <table className="w-full text-left text-sm">
              <thead className="text-xs uppercase text-slate-500">
                <tr>
                  <th className="px-4 py-2 font-medium sm:px-5">Tid</th>
                  <th className="px-2 py-2 font-medium">Vem</th>
                  <th className="px-2 py-2 font-medium">Händelse</th>
                  <th className="px-2 py-2 font-medium">Objekt</th>
                  <th className="px-2 py-2 font-medium">Detaljer</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 align-top">
                {entries.map((e) => (
                  <tr key={e.id}>
                    <td className="whitespace-nowrap px-4 py-2 sm:px-5">{formatDateTime(e.at)}</td>
                    <td className="px-2 py-2" title={e.actorEmail}>
                      {e.actorName || e.actorEmail || 'Systemet'}
                    </td>
                    <td className="px-2 py-2 font-mono text-xs">{e.action}</td>
                    <td className="px-2 py-2 text-xs text-slate-500">{e.targetType && `${e.targetType} ${e.targetId}`}</td>
                    <td className="max-w-xs truncate px-2 py-2 font-mono text-xs text-slate-500" title={JSON.stringify(e.details)}>
                      {Object.keys(e.details).length > 0 ? JSON.stringify(e.details) : ''}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {log.hasNextPage && (
            <div className="mt-3">
              <Button variant="secondary" onClick={() => void log.fetchNextPage()} disabled={log.isFetchingNextPage}>
                Visa äldre
              </Button>
            </div>
          )}
        </Card>
      )}
    </div>
  )
}
