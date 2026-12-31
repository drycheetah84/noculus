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

# Names that stand in for Meta's inside patched system apps: each has the length
# of the one it replaces and sorts next to it.
hosts='graph.oculus.com=gro.fluxless.net,graph.facebook.com=grafb.fluxless.net,meta.graph.meta.com=metagr.fluxless.net,realitylabs-graph.oculus.com=realitylabs-noc.fluxless.net,graph-fallback.oculus.com=graph-fallbk.fluxless.net,graph.facebook-hardware.com=graph-hardware.fluxless.net,rupload.facebook.com=rupload.fluxless.net'
sed -i '/^META_PATCH_HOSTS=/d; /^META_PATCH_STRINGS=/d; /^META_PATCH_BUNDLES=/d; /^META_GATEWAY_/d' .env
echo "META_PATCH_HOSTS=$hosts" >> .env
# Metacam puts "rupload." and "facebook.com" together itself.
# The chat's uploads come in chunks and also announce their length, which
# Cloudflare refuses.
echo 'META_PATCH_STRINGS=Metacam:facebook.com=fluxless.net,SocialPlatform:Content-Length=X-Content-Size' >> .env
# Only for headsets flashed with --presence.
echo 'META_PATCH_BUNDLES=com.meta.quest:gateway.facebook.com=gateway.fluxless.net' >> .env
# Its live connection doesn't pass through Cloudflare, so this name points at
# the machine itself. Using the port needs one setting from an administrator:
#   echo net.ipv4.ip_unprivileged_port_start=443 | sudo tee /etc/sysctl.d/50-noculus.conf && sudo sysctl --system
{ echo 'META_GATEWAY_LISTEN=:443'; echo 'META_GATEWAY_HOST=gateway.fluxless.net'; } >> .env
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
mkdir -p data/downloads
mv "$new"/downloads/* data/downloads/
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
# One more name for each server of Meta's that patched apps ask for. The chat
# engine puts "web." and the domain of graph.facebook.com together itself.
names="$hosts,web.facebook.com=web.fluxless.net"
cp tunnel.yml tunnel.yml.old
{
  sed -n '/^tunnel:/p; /^credentials-file:/p' tunnel.yml.old
  echo 'ingress:'
  echo '  - path: ^/metrics'
  echo '    service: http_status:404'
  for h in "$name" $(tr ',' '\n' <<< "$names" | cut -d= -f2); do
    echo "  - hostname: $h"
    echo "    service: http://127.0.0.1:$port"
  done
  echo '  - service: http_status:404'
} > tunnel.yml
bin/cloudflared tunnel --config tunnel.yml ingress validate || { mv tunnel.yml.old tunnel.yml; exit 1; }
if ! cmp -s tunnel.yml tunnel.yml.old; then
  id=$(sed -n 's/^tunnel: //p' tunnel.yml)
  for h in $(tr ',' '\n' <<< "$names" | cut -d= -f2); do
    # Refuses a name that points somewhere else already.
    dns=$(bin/cloudflared tunnel route dns "$id" "$h" 2>&1) || { echo "$dns"; mv tunnel.yml.old tunnel.yml; exit 1; }
    echo "$dns"
    if ! grep -qE "(^|[^.a-z0-9-])${h//./\\.}([^.a-z0-9-]|\.?$)" <<< "$dns"; then
      echo "The name was made in the wrong domain. Remove it in Cloudflare."; mv tunnel.yml.old tunnel.yml; exit 1
    fi
  done
  systemctl --user restart noculus-tunnel.service
fi
systemctl --user enable --now noculus-tunnel.service 2> /dev/null
systemctl --user is-active noculus noculus-tunnel
echo 'User services that failed:'
systemctl --user list-units --failed --plain --no-legend
echo 'Running:'
systemctl --user list-units --type=service --state=running --plain --no-legend | awk '{print $1}' | xargs
echo "Lowest port for everybody: $(cat /proc/sys/net/ipv4/ip_unprivileged_port_start)"
if ss -ltn | grep -q ':443 '; then echo 'Port 443: in use'; else echo 'Port 443: nobody listens'; fi
if curl -s -k --max-time 5 -o /dev/null --resolve gateway.fluxless.net:443:127.0.0.1 https://gateway.fluxless.net/readyz; then echo 'Gateway: answers here'; else echo 'Gateway: no answer here'; fi
