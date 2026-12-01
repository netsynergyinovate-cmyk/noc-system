#!/bin/sh
# Deploy otomatis NOC di server Coolify (dipasang di crontab user server, tiap 3 menit).
# GitHub Actions membangun image ke GHCR, tapi runner GitHub tidak bisa menjangkau Coolify di IP
# privat; jadi server sendiri yang mengecek: image `latest` berbeda dari yang sedang jalan -> minta
# Coolify redeploy lewat API lokal. Token (izin `deploy` saja) ada di ~/.config/noc-autodeploy/token.
#
#   */3 * * * * /home/netsi/.local/bin/coolify-autodeploy.sh >> /home/netsi/.local/state/noc-autodeploy.log 2>&1
set -eu

UUID="${COOLIFY_APP_UUID:-fvw1dgrtejbrtjvgo16c53vj}"
REGISTRY="ghcr.io/netsynergyinovate-cmyk/noc-system"
SERVICES="app backend migrator genieacs"
CONF="$HOME/.config/noc-autodeploy"
STATE="$CONF/last-triggered"
API="${COOLIFY_API:-http://127.0.0.1:8000/api/v1}"

exec 9>"$CONF/lock"
flock -n 9 || exit 0

latest="" running=""
for svc in $SERVICES; do
  img="$REGISTRY-$svc:latest"
  docker pull -q "$img" >/dev/null 2>&1 || { echo "$(date -Is) gagal pull $img"; exit 0; }
  latest="$latest $(docker image inspect -f '{{.Id}}' "$img")"
  cid=$(docker ps -a --filter "name=^$svc-$UUID" --format '{{.ID}}' | head -1)
  running="$running $(docker inspect -f '{{.Image}}' "$cid" 2>/dev/null || echo none)"
done

[ "$latest" = "$running" ] && exit 0
# Image ini sudah pernah dipicu: jangan memicu ulang tiap 3 menit (deploy berjalan atau gagal; lihat Coolify).
[ "$latest" = "$(cat "$STATE" 2>/dev/null || true)" ] && exit 0

if curl -fsS -X POST -H "Authorization: Bearer $(cat "$CONF/token")" "$API/deploy?uuid=$UUID&force=false"; then
  echo
  printf '%s' "$latest" > "$STATE"
  echo "$(date -Is) deploy dipicu: image baru terdeteksi"
else
  echo "$(date -Is) gagal memicu deploy Coolify"
fi
