#!/bin/bash
# Sets up Postgres for TootitHR inside a fresh Debian 13 LXC (tootithr-db).
# Run as root in that container:  bash tootithr-db-setup.sh <tootithr address>
# where <tootithr address> is the TootitHR container's IP (only it may connect).
# Prints the TOOTITHR_DATABASE_URL for /etc/tootithr/tootithr.env on the host.
# Safe to run again: it keeps the role's password unless --new-password.
set -euo pipefail

app_ip=${1:?usage: tootithr-db-setup.sh <tootithr container IP> [--new-password]}
new_pw=0
[ "${2:-}" = "--new-password" ] && new_pw=1

apt-get update -q
DEBIAN_FRONTEND=noninteractive apt-get install -y -q postgresql unattended-upgrades
ver=$(ls /etc/postgresql | sort -V | tail -n1)
conf=/etc/postgresql/$ver/main
systemctl enable --now postgresql

psql_() { su postgres -c "psql -v ON_ERROR_STOP=1 -qtA $*"; }
pw=
if [ "$(psql_ "-c \"SELECT 1 FROM pg_roles WHERE rolname = 'tootithr'\"")" != 1 ]; then
  pw=$(head -c 512 /dev/urandom | tr -dc 'A-Za-z0-9' | cut -c1-32)
  psql_ "-c \"CREATE ROLE tootithr LOGIN PASSWORD '$pw'\""
elif [ "$new_pw" = 1 ]; then
  pw=$(head -c 512 /dev/urandom | tr -dc 'A-Za-z0-9' | cut -c1-32)
  psql_ "-c \"ALTER ROLE tootithr PASSWORD '$pw'\""
fi
if [ "$(psql_ "-c \"SELECT 1 FROM pg_database WHERE datname = 'tootithr'\"")" != 1 ]; then
  su postgres -c "createdb -O tootithr tootithr"
fi

# Listen on the network, and let only the TootitHR container in.
cat > "$conf/conf.d/tootithr.conf" <<CONF
listen_addresses = '*'
password_encryption = scram-sha-256
CONF
sed -i '/# tootithr$/d' "$conf/pg_hba.conf"
echo "host tootithr tootithr $app_ip/32 scram-sha-256 # tootithr" >> "$conf/pg_hba.conf"
systemctl restart postgresql

self=$(hostname -I | awk '{print $1}')
echo
if [ -n "$pw" ]; then
  echo "TOOTITHR_DATABASE_URL=postgres://tootithr:$pw@$self:5432/tootithr?sslmode=disable"
else
  echo "Role tootithr already existed; its password is unchanged (use --new-password for a new one)."
fi
