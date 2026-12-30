#!/bin/bash
# Runs on the server in the folder of a freshly copied release.
# "check" only looks; "deploy" builds and starts Noculus.
set -euo pipefail
base="$HOME/noculus"

docker=(docker)
if command -v docker > /dev/null && ! docker info > /dev/null 2>&1; then docker=(sudo -n docker); fi

if [ "$1" = check ]; then
  head -3 /etc/os-release
  echo "cpus: $(nproc)"
  free -h
  df -h /
  "${docker[@]}" --version || echo 'no docker'
  "${docker[@]}" compose version || echo 'no docker compose'
  sudo -n true 2> /dev/null && echo 'sudo works without a password' || echo 'sudo needs a password'
  ss -tln
  echo '--- tools'
  id
  loginctl show-user "$USER" -p Linger 2> /dev/null || true
  systemctl --user is-system-running 2>&1 || true
  for t in cloudflared psql postgres tmux screen node go curl openssl; do printf '%s: ' "$t"; command -v "$t" || echo no; done
  ls /usr/lib/postgresql 2> /dev/null || echo 'no postgres'
  echo '--- tunnels (tokens hidden)'
  hide() { sed -E 's/(--token(=| +))[^ ]+/\1HIDDEN/g; s/eyJ[A-Za-z0-9_=-]+/HIDDEN/g'; }
  ps -eo user:16,args | grep '[c]loudflared' | hide | cut -c1-220 || true
  ls ~/.cloudflared 2> /dev/null || echo 'no ~/.cloudflared'
  systemctl list-units --type=service --state=running --no-legend 2> /dev/null | grep -i cloudflared | hide || true
  systemctl --user list-units --type=service --state=running --no-legend --plain 2> /dev/null | awk '{print $1}' || true
  exit
fi

"${docker[@]}" compose version > /dev/null || { echo 'Docker with the compose plugin is missing on the server.'; exit 1; }
if [ ! -f "$base/.env" ]; then
  if ss -tln | grep -qE ':8080\s'; then echo 'Something else already uses port 8080.'; exit 1; fi
  umask 077
  {
    echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
    echo "META_ADMIN_TOKEN=$(openssl rand -hex 32)"
    echo "META_REGISTRATION_CODE=$(openssl rand -hex 6)"
    echo 'META_PUBLIC_BASE_URL=http://127.0.0.1:8080'
  } > "$base/.env"
  echo "Made new secrets in $base/.env"
fi
"${docker[@]}" compose -p noculus --env-file "$base/.env" -f docker-compose.yml -f deploy/docker-compose.server.yml up --build -d
for _ in $(seq 30); do
  if curl -fs http://127.0.0.1:8080/readyz > /dev/null; then echo 'Noculus is up.'; exit; fi
  sleep 2
done
"${docker[@]}" compose -p noculus --env-file "$base/.env" -f docker-compose.yml -f deploy/docker-compose.server.yml logs --tail 50 meta-server
exit 1
