#!/bin/bash
# Installs or updates Noculus from the bundle in this folder. Runs on the server
# as an ordinary user and touches nothing outside ~/noculus, the
# noculus*.service files and one Cloudflare tunnel called noculus.
set -euo pipefail
umask 077
name=noculus.fluxless.net
port=18180
new=$(cd "$(dirname "$0")" && pwd)
base="$HOME/noculus"
units="$HOME/.config/systemd/user"
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
mkdir -p "$base/bin" "$base/data" "$base/pki" "$units"
cd "$base"

if [ ! -f .env ]; then
  if ss -tln | grep -qE ":$port\s"; then echo "Port $port is already in use."; exit 1; fi
  {
    echo "META_LISTEN_ADDR=127.0.0.1:$port"
    echo "META_PUBLIC_BASE_URL=https://$name"
    echo "META_DATA_DIR=$base/data"
    echo "META_PKI_DIR=$base/pki"
    echo 'META_CLIENT_IP_HEADER=CF-Connecting-IP'
    echo "META_ADMIN_TOKEN=$(openssl rand -hex 32)"
  } > .env
  echo 'Made the settings and secrets in ~/noculus/.env'
fi

sed -i '/^META_REGISTRATION_CODE=/d' .env # sign-up is open now

# The first install kept its data in PostgreSQL. Don't leave accounts behind there.
if [ -d db ]; then
  token=$(sed -n 's/^META_ADMIN_TOKEN=//p' .env)
  users=$(curl -fsS -H @- "http://127.0.0.1:$port/admin/v1/users" <<< "Authorization: Bearer $token")
  n=$({ grep -o '"email"' <<< "$users" || true; } | wc -l)
  echo "Accounts in the old database: $n"
  if [ "$n" != 0 ]; then echo 'They have to be moved first. Nothing was changed.'; exit 1; fi
fi

[ -f bin/meta-server ] && cp bin/meta-server bin/meta-server.old
mv "$new/meta-server" bin/meta-server.new
mv bin/meta-server.new bin/meta-server
cp "$new"/noculus*.service "$units/"
systemctl --user daemon-reload
systemctl --user enable --now noculus.service 2> /dev/null
systemctl --user restart noculus.service
healthy() { for _ in $(seq 30); do curl -fs "http://127.0.0.1:$port/readyz" > /dev/null && return; sleep 1; done; return 1; }
if ! healthy; then
  journalctl --user -u noculus.service -n 40 --no-pager || true
  if [ -f bin/meta-server.old ]; then
    echo 'The new version does not start, so the old one is back.'
    mv bin/meta-server.old bin/meta-server
    systemctl --user restart noculus.service
  fi
  exit 1
fi
echo "Noculus runs on 127.0.0.1:$port"
if [ -d db ]; then
  systemctl --user disable --now noculus-db.service 2> /dev/null
  rm "$units/noculus-db.service"
  systemctl --user daemon-reload
  sed -i '/^META_DATABASE_URL=/d' .env
  mkdir old-postgresql
  mv db run pg pg-* old-postgresql/
  echo 'PostgreSQL is off. Its files are in ~/noculus/old-postgresql.'
fi
ls -l data/*.db
df -h data | tail -1

if [ ! -f tunnel.yml ]; then
  cp "$HOME/fluxless-site/bin/cloudflared" bin/cloudflared
  [ -f tunnel.json ] || bin/cloudflared tunnel --credentials-file "$base/tunnel.json" create noculus
  id=$(sed -E 's/.*"TunnelID":"([^"]+)".*/\1/' tunnel.json)
  # Refuses a name that exists already. Without rights to the zone, cloudflared
  # would add the name below another domain, so look at what it says it made.
  dns=$(bin/cloudflared tunnel route dns "$id" "$name" 2>&1) || { echo "$dns"; exit 1; }
  echo "$dns"
  if ! grep -qE "(^|[^.a-z0-9-])noculus\.fluxless\.net([^.a-z0-9-]|\.?$)" <<< "$dns"; then
    echo "The name was made in the wrong domain. Remove it in Cloudflare."; exit 1
  fi
  cat > tunnel.yml.new <<Y
tunnel: $id
credentials-file: $base/tunnel.json
ingress:
  - hostname: $name
    path: ^/metrics
    service: http_status:404
  - hostname: $name
    service: http://127.0.0.1:$port
  - service: http_status:404
Y
  mv tunnel.yml.new tunnel.yml
fi
systemctl --user enable --now noculus-tunnel.service 2> /dev/null
systemctl --user is-active noculus noculus-tunnel
echo 'User services that failed:'
systemctl --user list-units --failed --plain --no-legend
echo 'Running:'
systemctl --user list-units --type=service --state=running --plain --no-legend | awk '{print $1}' | xargs
