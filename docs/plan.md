# Plan för TootitHR

TootitHR är ett HR-system för ett bolag med ungefär 200 anställda och
konsulter. Det byggs på samma plattform som ProWiki: en Go-binär med
inbyggt React-gränssnitt, Postgres som enda beroende, inloggning med lokala
konton eller Entra ID, granskningslogg, krypterad backup och inställningar
i appen.

## Mål för första versionen

1. **Personregister och organisation**: alla anställda och konsulter med
   kontaktuppgifter, anställningsform, befattning, avdelning, chef, start-
   och slutdatum. Organisationsträd och personalkatalog.
2. **Frånvaro och ledighet**: semester, sjukfrånvaro, VAB, föräldraledighet
   och annan ledighet. Ansökan, attest av chef, semestersaldo, kalender.
3. **On- och offboarding**: checklistor från mallar, uppgifter med ansvarig
   och förfallodatum räknat från start- eller slutdatum, påminnelser.
4. **Dokument och medarbetarsamtal**: dokument per person (avtal, intyg)
   med behörighet som personens uppgifter. Medarbetar- och lönesamtal med
   anteckningar och mål.
5. **Rapporter och export**: personalstatistik, frånvarorapport, export till
   Excel/CSV för lön.

## Roller och behörighet

Se [permissions.md](permissions.md). Kort: alla ser sin egen information
och personalkatalogen, chefer ser och attesterar för sina medarbetare, HR
ser och ändrar allt, administratörer sköter konton och inställningar.

## Arbetet i spår

Plattformen (spår 0) är klar först. Därefter körs spår 1–5 parallellt, i
egna trådar och egna grenar. Varje spår håller sig i sina egna mappar och
möts bara i några listfiler där konflikter är triviala:
`internal/modules/modules.go`, `web/src/nav.ts`, `web/src/modules.tsx` och
`internal/apispec/openapi.yaml`.

| Spår | Innehåll | Go-paket | Webbmapp | Migreringar |
|---|---|---|---|---|
| 0 Plattform | Inloggning, roller, granskningslogg, backup, inställningar, GUI-ram, drift (Fly.io), CI/CD | `auth`, `audit`, `backup`, `settings`, ... | `web/src/platform`, `web/src/ui` | 00001–00099 |
| 1 Personer och organisation | Personregister, anställning/uppdrag, avdelningar och organisationsträd, chef, personalkatalog, min profil, import från CSV/Excel | `internal/people` | `web/src/people` | 00100–00199 |
| 2 Frånvaro | Frånvarotyper, ansökan och attest, semestersaldo, kalender, sjukanmälan, VAB | `internal/absence` | `web/src/absence` | 00200–00299 |
| 3 On- och offboarding | Mallar, checklistor per person, uppgifter, påminnelser via e-post | `internal/onboarding` | `web/src/onboarding` | 00300–00399 |
| 4 Dokument och samtal | Dokument per person (i Postgres), medarbetar- och lönesamtal, mål | `internal/documents`, `internal/reviews` | `web/src/documents`, `web/src/reviews` | 00400–00499 |
| 5 Rapporter | Statistik, frånvarorapport, export (CSV/Excel), startsidans kort | `internal/reports` | `web/src/reports` | 00500–00599 |

Spår 2–5 behöver personregistret (spår 1). För att de ska kunna börja
samtidigt levererar spår 1 först, i en egen liten PR, tabellen `people`
med `id`, `user_id`, `email`, `first_name`, `last_name`, `manager_id`,
`org_unit_id`, `employment_type`, `start_date`, `end_date` och Go-funktionen
`people.Access` (vem får se och ändra en person). Övriga spår bygger mot
den och lägger inte till egna persontabeller.

## Regler för varje spår

- Läs `CLAUDE.md`, `CONTEXT.md`, `docs/permissions.md` och
  `internal/platform/platform.go` först.
- Ett Go-paket med `Register(r platform.Router, d platform.Deps) []platform.Job`,
  tillagt i `internal/modules/modules.go`.
- Varje ändring av HR-data skrivs till granskningsloggen med
  `audit.Record` i samma transaktion.
- Varje endpoint beskrivs i `openapi.yaml`; kör `npm run gen:api`.
- Gränssnittet på svenska, med komponenterna i `web/src/ui/ui.tsx`.
- Tester: Go-tester mot databasen (`testdb`) för behörighet och regler,
  vitest för gränssnittet. `make lint test build` ska vara grönt.
- Små PR:er mot `main` som mergas när CI är grönt. Varje merge till `main`
  driftsätts automatiskt.

## Drift

Produktionen körs på Fly.io i Stockholm (`arn`) med Postgres i samma
region, se [deploy/fly.md](deploy/fly.md). Adressen blir
`https://hr.tootit.se` när DNS pekar dit. Backup tas varje natt, krypterad,
till en S3-bucket (Tigris på Fly.io). Varje merge till `main` bygger en ny
image och driftsätter den.
