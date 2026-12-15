import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { throwIfError } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Badge, Button, Card, ErrorText, Loading, PageHeader } from '../ui/ui.tsx'
import { formatDateTime } from '../lib/format.ts'

const key = ['admin', 'backups'] as const

function size(n: number) {
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} GB`
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MB`
  if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} kB`
  return `${n} B`
}

/** Encrypted backups: when the next one runs, the latest ones, and a button to make one now. */
export function Backups() {
  const client = useApi()
  const qc = useQueryClient()
  const status = useQuery({
    queryKey: key,
    queryFn: async () => throwIfError(await client.GET('/admin/backups')),
    refetchInterval: (q) => (q.state.data?.backups.some((b) => b.state === 'running') ? 2000 : false),
  })
  const start = useMutation({
    mutationFn: async () => throwIfError(await client.POST('/admin/backups')),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  })
  const s = status.data
  return (
    <div className="max-w-4xl space-y-6">
      <PageHeader
        title="Backup"
        description="Hela databasen, inklusive dokument, komprimeras och krypteras med lösenfrasen. Återställning beskrivs i docs/backup.md."
        actions={
          s?.enabled && (
            <Button onClick={() => start.mutate()} disabled={start.isPending}>
              Ta backup nu
            </Button>
          )
        }
      />
      {status.isPending && <Loading />}
      <ErrorText error={status.error ?? start.error} />
      {s && !s.enabled && (
        <Card>
          <p className="text-sm text-amber-800">
            Schemalagd backup är avstängd. Välj mål och lösenfras under{' '}
            <Link to="/admin/settings" className="underline">
              Inställningar
            </Link>
            .
          </p>
        </Card>
      )}
      {s?.enabled && (
        <Card title="Schema">
          <p className="text-sm text-slate-600">
            Varje dag klockan {String(s.hourUtc).padStart(2, '0')}:00 UTC till <span className="font-mono">{s.target}</span>. De {s.keep} senaste lyckade
            sparas. Nästa: {formatDateTime(s.next)}.
          </p>
        </Card>
      )}
      {s && s.backups.length > 0 && (
        <Card title="Senaste">
          <div className="-mx-4 overflow-x-auto sm:-mx-5">
            <table className="w-full text-left text-sm">
              <thead className="text-xs uppercase text-slate-500">
                <tr>
                  <th className="px-4 py-2 font-medium sm:px-5">Startad</th>
                  <th className="px-2 py-2 font-medium">Status</th>
                  <th className="px-2 py-2 font-medium">Storlek</th>
                  <th className="px-2 py-2 font-medium">Rader</th>
                  <th className="px-2 py-2 font-medium">Av</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {s.backups.map((b) => (
                  <tr key={b.id}>
                    <td className="px-4 py-2 sm:px-5" title={b.name}>
                      {formatDateTime(b.startedAt)}
                    </td>
                    <td className="px-2 py-2">
                      {b.state === 'succeeded' && <Badge tone="green">{b.deletedAt ? 'Rensad' : 'Klar'}</Badge>}
                      {b.state === 'running' && <Badge tone="amber">Pågår</Badge>}
                      {b.state === 'failed' && (
                        <span title={b.error}>
                          <Badge tone="red">Misslyckades</Badge>
                        </span>
                      )}
                    </td>
                    <td className="px-2 py-2">{b.state === 'succeeded' ? size(b.size) : '–'}</td>
                    <td className="px-2 py-2">{b.state === 'succeeded' ? b.rows.toLocaleString('sv-SE') : '–'}</td>
                    <td className="px-2 py-2 text-slate-500">{b.trigger === 'scheduled' ? 'Schema' : (b.startedBy?.name ?? '–')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}
    </div>
  )
}
