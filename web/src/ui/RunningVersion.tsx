import { useQuery } from '@tanstack/react-query'
import { throwIfError } from '../api/client.ts'
import { keys, useApi } from '../lib/api.ts'
import { formatDateTime } from '../lib/format.ts'

/** Which build of TootitHR is running: commit, build time and when it was deployed (started). */
export function RunningVersion() {
  const client = useApi()
  const meta = useQuery({ queryKey: keys.meta, queryFn: async () => throwIfError(await client.GET('/meta')), staleTime: 60_000 })
  if (!meta.data) return null
  const { version, commit, buildTime, startedAt } = meta.data
  const short = commit ? commit.slice(0, 7) : version
  return (
    <div aria-label="Version som körs" className="border-t border-slate-200 px-2 pt-2 text-[11px] leading-4 text-slate-500">
      <div>
        Version{' '}
        {commit ? (
          <a href={`https://github.com/clbi/TootitHR/commit/${commit}`} target="_blank" rel="noreferrer" title={commit} className="font-mono hover:underline">
            {short}
          </a>
        ) : (
          <span className="font-mono">{short}</span>
        )}
      </div>
      {buildTime && <div>Byggd {formatDateTime(buildTime)}</div>}
      {startedAt && <div>Driftsatt {formatDateTime(startedAt)}</div>}
    </div>
  )
}
