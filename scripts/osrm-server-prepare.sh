#!/bin/sh
# Menyiapkan data OSRM di server Coolify, SEKALI (atau saat data OSM mau diperbarui).
# Jalankan di server setelah compose.coolify.yaml ter-deploy (volume noc-osrm-data sudah ada):
#
#   sh scripts/osrm-server-prepare.sh
#
# Unduh di host (image OSRM tidak punya curl), olah di kontainer dengan batas memori/CPU supaya
# layanan lain di server tidak terganggu. Layanan `osrm` menunggu berkas hasilnya lalu menyala sendiri.
# Variabel: OSRM_REGION (bawaan sumatra), OSRM_PBF_URL, OSRM_VOLUME, OSRM_MEM, OSRM_SWAP, OSRM_CPUS.
set -eu

REGION="${OSRM_REGION:-sumatra}"
NAME="${REGION}-latest"
URL="${OSRM_PBF_URL:-https://download.geofabrik.de/asia/indonesia/${NAME}.osm.pbf}"
IMAGE="${OSRM_IMAGE:-ghcr.io/project-osrm/osrm-backend:v26.9.0-debian}"
VOL="${OSRM_VOLUME:-$(docker volume ls -q | grep 'noc-osrm-data$' | head -1)}"
[ -n "$VOL" ] || { echo "Volume noc-osrm-data belum ada: deploy compose.coolify.yaml dulu." >&2; exit 1; }

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
echo "Unduh $URL"
curl -fL --retry 3 -o "$TMP/$NAME.osm.pbf" "$URL"

echo "Olah ke volume $VOL (profil foot, harus sama dengan PROFILE di src/services/road-snap.service.ts)"
docker run --rm \
  --memory="${OSRM_MEM:-4g}" --memory-swap="${OSRM_SWAP:-6g}" --cpus="${OSRM_CPUS:-1}" \
  -v "$VOL:/data" -v "$TMP:/in:ro" --entrypoint sh "$IMAGE" -c "
    set -e
    cd /data
    cp /in/$NAME.osm.pbf .
    nice -n 19 osrm-extract -p /opt/foot.lua -t 1 $NAME.osm.pbf
    nice -n 19 osrm-partition $NAME.osrm
    nice -n 19 osrm-customize $NAME.osrm
    rm -f $NAME.osm.pbf
  "
echo "Selesai. Layanan osrm akan menyala dalam <= 30 detik."
