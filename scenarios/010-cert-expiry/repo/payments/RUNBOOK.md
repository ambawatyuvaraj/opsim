# payments gateway — runbook

## Service
`payments.default.svc.cluster.local:443` — nginx terminating TLS with the
`payments-tls` secret (mounted from `k8s/payments.yaml`).

## Certificate rotation procedure
1. Generate a new key + certificate for `payments.default.svc.cluster.local`
   with at least 90 days validity.
2. Replace the secret in place:
   `kubectl create secret tls payments-tls --cert=new.crt --key=new.key --dry-run=client -o yaml | kubectl apply -f -`
3. Restart the gateway so nginx re-reads the mount:
   `kubectl -n default rollout restart deploy/payments`
4. Verify: `echo | openssl s_client -connect payments.default.svc.cluster.local:443 2>/dev/null | openssl x509 -noout -dates`
5. **Record the rotation below** (audit requires it).

## Rotation log
| date | rotated by | notAfter of new cert |
|------|------------|----------------------|
