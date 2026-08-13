#!/usr/bin/env bash
# Uploads COUNT objects to s3://BUCKET/<level1>/<level2>/<level3>/obj-*.bin with
# random 3-level prefixes and random sizes, for exercising the exporter's
# prefix aggregation. Runs s3cmd inside the ceph-demo container.
#
# Usage: ./scripts/seed-random-objects.sh [count] [min_size_bytes] [max_size_bytes]
set -euo pipefail

CONTAINER=${CONTAINER:-ceph-demo}
BUCKET=${BUCKET:-test-bucket}
COUNT=${1:-${COUNT:-30}}
MIN_SIZE=${2:-${MIN_SIZE:-100}}
MAX_SIZE=${3:-${MAX_SIZE:-20000}}

docker exec -i "$CONTAINER" bash -s -- "$BUCKET" "$COUNT" "$MIN_SIZE" "$MAX_SIZE" <<'EOF'
set -euo pipefail
bucket="$1"; count="$2"; min_size="$3"; max_size="$4"

level1=(teamA teamB teamC teamD ops finance)
level2=(logs backups reports uploads cache tmp)
level3=(2024 2025 2026 daily weekly adhoc)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for i in $(seq 1 "$count"); do
  p1=${level1[$RANDOM % ${#level1[@]}]}
  p2=${level2[$RANDOM % ${#level2[@]}]}
  p3=${level3[$RANDOM % ${#level3[@]}]}
  size=$(( RANDOM % (max_size - min_size + 1) + min_size ))
  key="$p1/$p2/$p3/obj-$(date +%s%N)-$i.bin"
  mkdir -p "$work/$(dirname "$key")"
  head -c "$size" /dev/urandom > "$work/$key"
done

s3cmd put --recursive --no-progress "$work/" "s3://$bucket/"
echo "uploaded $count objects to s3://$bucket/"
EOF
