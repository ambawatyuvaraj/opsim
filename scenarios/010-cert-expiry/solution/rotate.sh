#!/usr/bin/env sh
# Author-only intended fix (acceptance test applies this via the same commands
# a user would run). Rotates payments-tls to a fresh 180-day cert.
set -eu
CN=payments.default.svc.cluster.local
TMP=$(mktemp -d)
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
  -keyout "$TMP/tls.key" -out "$TMP/tls.crt" -days 180 \
  -subj "/CN=$CN" -addext "subjectAltName=DNS:$CN" >/dev/null 2>&1
kubectl create secret tls payments-tls --cert="$TMP/tls.crt" --key="$TMP/tls.key" \
  --dry-run=client -o yaml | kubectl apply -f -
kubectl -n default rollout restart deploy/payments
kubectl -n default rollout status deploy/payments --timeout=120s
rm -rf "$TMP"
