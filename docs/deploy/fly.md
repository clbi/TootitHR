# Produktion på Fly.io

Produktionen kör samma container-image som alla andra installationer
(`Dockerfile`): en Fly-maskin i Stockholm (`arn`) som alltid är igång,
Fly Managed Postgres i samma region och en Tigris-bucket för de krypterade
nattliga backuperna. `fly.toml` beskriver appen och
`.github/workflows/deploy-fly.yml` driftsätter `main` efter varje merge när
CI är grönt.

| Del | Lösning |
|---|---|
| App | Fly-appen `tootithr`, 1 delad vCPU och 512 MB, alltid igång |
| Databas | Fly Managed Postgres i `arn`, `DATABASE_URL` sätts av `fly mpg attach` |
| Backup | TootitHR:s egen krypterade backup varje natt 01:00 UTC till Tigris, 30 sparas; dessutom Fly MPG:s dagliga backup |
| HTTPS | Fly-certifikat för `hr.tootit.se` (Let's Encrypt) |
| Driftsättning | Varje merge till `main` → CI → `flyctl deploy` |

## Engångsuppsättning

Kör från en dator med `flyctl` inloggad (`fly auth whoami`).

1. Skapa appen. Är namnet upptaget, välj ett annat och byt `app` i
   `fly.toml` och adressen i `deploy-fly.yml`.

   ```sh
   fly apps create tootithr
   ```

2. Skapa databasen och koppla den till appen. `fly mpg create` frågar
   efter plan; välj minst *Basic* för produktion (*Development* pausar
   efter inaktivitet).

   ```sh
   fly mpg create --name tootithr-db --region arn
   fly mpg attach <cluster-id> -a tootithr      # sätter DATABASE_URL
   ```

3. Skapa bucketen för backup. Kommandot sätter `BUCKET_NAME`,
   `AWS_ENDPOINT_URL_S3`, `AWS_REGION`, `AWS_ACCESS_KEY_ID` och
   `AWS_SECRET_ACCESS_KEY`, som TootitHR läser.

   ```sh
   fly storage create --name tootithr-backups -a tootithr
   ```

4. Sätt hemligheterna. **Spara nyckeln och lösenfrasen i en
   lösenordshanterare**: utan dem går backuperna inte att läsa och sparade
   lösenord i inställningarna går förlorade.

   ```sh
   fly secrets set -a tootithr --stage \
     TOOTITHR_SECRET_KEY="$(openssl rand -base64 32)" \
     TOOTITHR_BACKUP_PASSPHRASE="$(openssl rand -base64 30)" \
     TOOTITHR_BOOTSTRAP_ADMIN_EMAIL=din.epost@tootit.se
   fly secrets list -a tootithr
   ```

   I PowerShell, där `openssl` saknas:
   `[Convert]::ToBase64String((1..32 | % { Get-Random -Max 256 }) -as [byte[]])`.

5. Certifikat för det egna namnet:

   ```sh
   fly certs add hr.tootit.se -a tootithr
   ```

   Lägg sedan till DNS-posten som kommandot visar, oftast en `CNAME` från
   `hr.tootit.se` till `tootithr.fly.dev` (eller A/AAAA-poster mot appens
   IP-adresser från `fly ips list`). `fly certs show hr.tootit.se` visar när
   certifikatet är klart.

6. Låt GitHub driftsätta: skapa en deploy-token och spara den som
   repository-hemligheten `FLY_API_TOKEN`.

   ```sh
   fly tokens create deploy -a tootithr -x 8760h | gh secret set FLY_API_TOKEN -R clbi/TootitHR
   ```

7. Första driftsättningen (sedan sköter GitHub det):

   ```sh
   fly deploy --remote-only
   ```

8. Logga in första gången. Adminkontot från steg 4 får en engångslänk i
   loggen, giltig i 24 timmar:

   ```sh
   fly logs -a tootithr --no-tail | grep -i "one-time link"
   ```

   Öppna länken, välj lösenord och bjud in HR under **Administration >
   Användare**. Entra ID ställs in under **Administration > Inställningar >
   Inloggning** (redirect-URI `https://hr.tootit.se/auth/callback/entra`).

Innan DNS pekar rätt går appen att nå på `https://tootithr.fly.dev`, men
inloggning med Entra ID och länkar i e-post använder `hr.tootit.se`.

## Så körs den

- Migreringar körs när servern startar (`TOOTITHR_MIGRATE_ON_START`, på som
  standard), under ett advisory lock så att två maskiner aldrig migrerar
  samtidigt.
- Fly kontrollerar `/readyz`, som pingar databasen. Vid `SIGTERM` slutar
  `/readyz` svara först, sedan får pågående anrop
  `TOOTITHR_SHUTDOWN_TIMEOUT` (15 s) på sig. Driftsättningen är rullande.
- Versionen som kör syns längst ner i menyn (commit, byggtid och när den
  driftsattes).

## Återställa från backup

Se [backup.md](../backup.md). Stoppa appen (`fly scale count 0 -a tootithr`),
nå databasen lokalt med `fly mpg proxy` och kör sedan, med samma lösenfras:

```sh
TOOTITHR_DATABASE_URL=<url via proxyn> TOOTITHR_BACKUP_PASSPHRASE=<lösenfras> \
  BUCKET_NAME=... AWS_ENDPOINT_URL_S3=... AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... \
  tootithr backup restore --name <backup> --replace
fly scale count 1 -a tootithr
```

`tootithr backup list` visar backuperna i bucketen.
