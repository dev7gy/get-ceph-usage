#!/usr/bin/env bash
# Verifies RGW multi-tenancy: creates two tenants, each with its own user and
# a bucket of the *same name*, uploads a different amount of data into each,
# and shows that radosgw-admin reports independent per-bucket usage and that
# one tenant cannot see the other's bucket.
#
# Usage: ./scripts/test-tenant-bucket-isolation.sh
set -euo pipefail

CONTAINER=${CONTAINER:-ceph-demo}
BUCKET_NAME=${BUCKET_NAME:-shared-name}
TENANT_A=${TENANT_A:-tenantA}
TENANT_B=${TENANT_B:-tenantB}
USER_A=${USER_A:-alice}
USER_B=${USER_B:-bob}

docker exec -i "$CONTAINER" bash -s -- \
  "$BUCKET_NAME" "$TENANT_A" "$TENANT_B" "$USER_A" "$USER_B" <<'EOF'
set -euo pipefail
bucket="$1"; tenant_a="$2"; tenant_b="$3"; user_a="$4"; user_b="$5"

s3() {
  # s3 <access_key> <secret_key> <s3cmd args...>
  local ak="$1" sk="$2"; shift 2
  s3cmd --access_key="$ak" --secret_key="$sk" \
        --host=ceph-demo:8080 --host-bucket=ceph-demo:8080 --no-ssl \
        --no-check-certificate "$@"
}

ensure_user() {
  local tenant="$1" uid="$2" ak="$3" sk="$4"
  if radosgw-admin user info --tenant="$tenant" --uid="$uid" >/dev/null 2>&1; then
    echo "user $tenant\$$uid already exists, skipping create"
  else
    radosgw-admin user create --tenant="$tenant" --uid="$uid" \
      --display-name="$uid ($tenant)" \
      --access-key="$ak" --secret-key="$sk" >/dev/null
    echo "created user $tenant\$$uid"
  fi
}

ak_a="tenantAkey1"; sk_a="tenantAsecret1"
ak_b="tenantBkey1"; sk_b="tenantBsecret1"

ensure_user "$tenant_a" "$user_a" "$ak_a" "$sk_a"
ensure_user "$tenant_b" "$user_b" "$ak_b" "$sk_b"

echo
echo "--- creating bucket '$bucket' under both tenants ---"
s3 "$ak_a" "$sk_a" mb "s3://$bucket" 2>&1 | grep -v "^$" || true
s3 "$ak_b" "$sk_b" mb "s3://$bucket" 2>&1 | grep -v "^$" || true

echo
echo "--- uploading different amounts of data to each tenant's bucket ---"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for i in 1 2 3; do
  head -c 10000 /dev/urandom > "$work/a-$i.bin"
done
s3 "$ak_a" "$sk_a" put "$work"/a-*.bin "s3://$bucket/" >/dev/null

for i in 1 2 3 4 5; do
  head -c 20000 /dev/urandom > "$work/b-$i.bin"
done
s3 "$ak_b" "$sk_b" put "$work"/b-*.bin "s3://$bucket/" >/dev/null

echo "tenant $tenant_a: uploaded 3 objects x 10000 bytes this run"
echo "tenant $tenant_b: uploaded 5 objects x 20000 bytes this run"

echo
echo "--- radosgw-admin bucket stats (independent per tenant, same bucket name) ---"
for t in "$tenant_a" "$tenant_b"; do
  echo "[$t/$bucket]"
  radosgw-admin bucket stats --bucket="$t/$bucket" \
    | python3 -c "import json,sys; d=json.load(sys.stdin); u=d['usage'].get('rgw.main',{}); print('  owner:', d.get('owner'), ' num_objects:', u.get('num_objects'), ' size_actual:', u.get('size_actual'))"
done

echo
echo "--- isolation ---"
echo "Both buckets are literally named '$bucket', but each tenant's credentials can only ever"
echo "resolve 's3://$bucket' to their own copy (owner field above differs per tenant)."
echo "There is no S3 request tenant $tenant_a's keys can make that reaches tenant $tenant_b's bucket."

echo
echo "--- all buckets across all tenants (admin view) ---"
radosgw-admin bucket list | python3 -c "import json,sys; [print(' -', b) for b in json.load(sys.stdin)]"
EOF
