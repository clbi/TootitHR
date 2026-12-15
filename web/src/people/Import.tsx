import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Download } from 'lucide-react'
import { useState } from 'react'
import { throwIfError, type Schemas } from '../api/client.ts'
import { useApi } from '../lib/api.ts'
import { Badge, Button, Card, ErrorText, PageHeader } from '../ui/ui.tsx'
import { peopleKeys } from './data.ts'

const headings = [
  'E-post',
  'Förnamn',
  'Efternamn',
  'Befattning',
  'Anställningsform',
  'Avdelning',
  'Chef',
  'Startdatum',
  'Slutdatum',
  'Telefon',
  'Kontor',
  'Anställningsnummer',
  'Konsultbolag',
  'Anhörig',
  'Personnummer',
  'Privat e-post',
  'Privat telefon',
  'Adress',
  'Postnummer',
  'Postort',
  'Bankkonto',
  'Anteckningar',
]

const example = [
  'anna.svensson@foretaget.se',
  'Anna',
  'Svensson',
  'Ekonom',
  'Tillsvidare',
  'Ekonomi',
  'chef@foretaget.se',
  '2024-03-01',
  '',
  '08-123 456 78',
  'Stockholm',
  '1001',
  '',
  'Erik Svensson 070-123 45 67',
  '19900101-1234',
  '',
  '',
  'Storgatan 1',
  '111 22',
  'Stockholm',
  '',
  '',
]

/** A CSV template that Excel opens directly (semicolons and a byte order mark). */
function templateUrl() {
  const csv = '﻿' + [headings, example].map((r) => r.join(';')).join('\r\n') + '\r\n'
  return 'data:text/csv;charset=utf-8,' + encodeURIComponent(csv)
}

const actions: Record<Schemas['ImportRow']['action'], { label: string; tone: 'green' | 'brand' | 'slate' | 'red' }> = {
  create: { label: 'Ny', tone: 'green' },
  update: { label: 'Ändras', tone: 'brand' },
  unchanged: { label: 'Oförändrad', tone: 'slate' },
  error: { label: 'Fel', tone: 'red' },
}

/** /people/import: add and update people from a CSV or Excel file (HR). */
export function ImportPeople() {
  const client = useApi()
  const qc = useQueryClient()
  const [file, setFile] = useState<File | null>(null)
  const run = useMutation({
    mutationFn: async ({ f, dryRun }: { f: File; dryRun: boolean }) =>
      throwIfError(
        await client.POST('/people/import', {
          params: { query: { dryRun } },
          body: (await f.arrayBuffer()) as unknown as string,
          bodySerializer: (b: unknown) => b as BodyInit,
          headers: { 'Content-Type': 'application/octet-stream' },
        }),
      ),
    onSuccess: (res) => {
      if (res.applied) {
        void qc.invalidateQueries({ queryKey: peopleKeys.all })
        void qc.invalidateQueries({ queryKey: peopleKeys.units })
      }
    },
  })
  const res = run.data
  const choose = (f: File | null) => {
    setFile(f)
    run.reset()
    if (f) run.mutate({ f, dryRun: true })
  }

  return (
    <div className="max-w-5xl space-y-6">
      <PageHeader
        title="Importera personal"
        description="Lägg till och uppdatera personer från en Excel- eller CSV-fil. Personer känns igen på e-postadressen; tomma celler lämnar uppgiften som den är."
      />
      <Card title="1. Välj fil">
        <p className="mb-3 text-sm text-slate-600">
          Första raden ska vara rubriker. Avdelningar som saknas skapas. I kolumnen Chef anges chefens e-postadress; chefen kan finnas i samma fil.{' '}
          <a href={templateUrl()} download="personal-mall.csv" className="inline-flex items-center gap-1 text-brand-700 hover:underline">
            <Download className="size-3.5" aria-hidden />
            Ladda ned mall
          </a>
        </p>
        <input
          type="file"
          aria-label="Fil"
          accept=".xlsx,.csv,.txt,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet,text/csv"
          onChange={(e) => choose(e.target.files?.[0] ?? null)}
          className="block text-sm file:mr-3 file:rounded-md file:border file:border-slate-300 file:bg-white file:px-3 file:py-1.5 file:text-sm file:font-medium hover:file:bg-slate-50"
        />
        <div className="mt-2">
          <ErrorText error={run.error} />
          {run.isPending && <p className="text-sm text-slate-500">Läser filen…</p>}
        </div>
      </Card>

      {res && (
        <Card title={res.applied ? 'Klart' : '2. Kontrollera och importera'}>
          <p className="mb-3 text-sm">
            {res.applied ? 'Importerat: ' : 'Filen ger: '}
            {res.created} nya, {res.updated} ändrade, {res.unchanged} oförändrade
            {res.failed > 0 && <span className="font-medium text-red-600">, {res.failed} med fel</span>}.
            {res.units.length > 0 && ` Nya avdelningar: ${res.units.join(', ')}.`}
          </p>
          {res.ignoredColumns.length > 0 && <p className="mb-3 text-sm text-amber-800">Kolumner som inte används: {res.ignoredColumns.join(', ')}.</p>}
          {!res.applied && res.failed > 0 && <p className="mb-3 text-sm text-red-600">Rätta raderna med fel i filen och välj den igen. Inget sparas förrän alla rader är rätt.</p>}
          {!res.applied && res.failed === 0 && res.created + res.updated > 0 && file && (
            <Button className="mb-3" disabled={run.isPending} onClick={() => run.mutate({ f: file, dryRun: false })}>
              Importera {res.created + res.updated} personer
            </Button>
          )}
          {res.applied && (
            <p className="mb-3 text-sm">
              <Link to="/people" className="text-brand-700 hover:underline">
                Till personalen
              </Link>
            </p>
          )}
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead className="text-xs text-slate-500">
                <tr>
                  <th className="py-1 pr-3 font-medium">Rad</th>
                  <th className="py-1 pr-3 font-medium">Person</th>
                  <th className="py-1 pr-3 font-medium">Resultat</th>
                  <th className="py-1 font-medium">Detaljer</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {res.rows.map((r) => (
                  <tr key={r.line} className="align-top">
                    <td className="py-1.5 pr-3 text-slate-500">{r.line}</td>
                    <td className="py-1.5 pr-3">
                      <span className="font-medium">{r.name || r.email || '–'}</span>
                      {r.name && r.name !== r.email && <span className="block text-xs text-slate-500">{r.email}</span>}
                    </td>
                    <td className="py-1.5 pr-3">
                      <Badge tone={actions[r.action].tone}>{actions[r.action].label}</Badge>
                    </td>
                    <td className="py-1.5 text-slate-600">{r.error ? <span className="text-red-600">{r.error}</span> : r.action === 'update' ? `${r.fields.length} fält` : ''}</td>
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
