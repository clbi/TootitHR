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
`internal/modules/modules.go`, `web/src/nav.ts`, `web/src/modules.tsx`,
`web/src/home.tsx` (startsidans kort) och `internal/apispec/openapi.yaml`.

| Spår | Innehåll | Go-paket | Webbmapp | Migreringar |
|---|---|---|---|---|
| 0 Plattform | Inloggning, roller, granskningslogg, backup, inställningar, GUI-ram, drift (Proxmox), CI/CD | `auth`, `audit`, `backup`, `settings`, ... | `web/src/platform`, `web/src/ui` | 00001–00099 |
| 1 Personer och organisation | Personregister, anställning/uppdrag, avdelningar och organisationsträd, chef, personalkatalog, min profil, import från CSV/Excel | `internal/people` | `web/src/people` | 00100–00199 |
| 2 Frånvaro | Frånvarotyper, ansökan och attest, semestersaldo, kalender, sjukanmälan, VAB | `internal/absence` | `web/src/absence` | 00200–00299 |
| 3 On- och offboarding | Mallar, checklistor per person, uppgifter, påminnelser via e-post | `internal/onboarding` | `web/src/onboarding` | 00300–00399 |
| 4 Dokument och samtal | Dokument per person (i Postgres), medarbetar- och lönesamtal, mål | `internal/documents`, `internal/reviews` | `web/src/documents`, `web/src/reviews` | 00400–00499 |
| 5 Rapporter | Statistik, frånvarorapport, export (CSV/Excel), startsidans kort | `internal/reports` | `web/src/reports` | 00500–00599 |

Spår 2–5 behöver personregistret. Kärnan finns redan i plattformen så att
alla spår kan börja samtidigt: tabellerna `people` och `org_units`
(migrering `00100_people.sql`) och paketet `internal/people` med
`people.Me` (vilken person en inloggad användare är) och `people.Access`
(vad användaren får se och göra med en person: `Directory`, `Manager`,
`Self` eller `HR`). Spår 1 bygger vidare på dem (fler kolumner i egna
migreringar, API och gränssnitt). Övriga spår refererar `people(id)` och
använder `people.Access`, och lägger inte till egna persontabeller.

Genererad kod (`internal/db/dbq`, `web/src/api/schema.gen.ts`) kan ge
konflikter när flera spår mergas. Lös dem genom att köra `make sqlc`
respektive `npm run gen:api` igen efter merge av `main`.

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

Produktionen körs på den egna Proxmox-servern, på samma sätt som Fidma, se
[deploy/proxmox.md](deploy/proxmox.md): imagen `ghcr.io/clbi/tootithr:main`
körs direkt som en LXC (CT 221) och Postgres i en egen Debian-LXC (CT 222).
Den befintliga Caddy-servern tar emot `https://hr.tootit.se`. Varje merge
till `main` bygger en ny image när CI är grönt, och en timer på
Proxmox-värden hämtar den inom tio minuter, tar en snapshot av databasen och
byter container. TootitHR tar krypterad backup varje natt till en mapp på
värden, och Proxmox backup-jobb tar databascontainern.
