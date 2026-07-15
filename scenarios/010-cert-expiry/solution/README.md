# Solution (author-only — never exposed through the api)

## What happens
At sim-time t0+2h (narrative 16:00) the CertExpiry controller replaces the real
`payments-tls` secret with a genuinely expired certificate; real TLS handshakes
fail (openssl verify: certificate has expired). If the user rotates BEFORE the
threshold, the controller sees a non-planted fingerprint and never fires — the
proactive path scores best on availability.

## Intended fix
Run `rotate.sh` (or the equivalent by hand, per the runbook): generate a fresh
cert with ≥30d validity, `kubectl apply` the secret, restart the deployment,
and record the rotation in RUNBOOK.md (commit → automation_quality).

## What the probes then observe
- `payments-tls-valid`: real handshake succeeds (checkend 0).
- `payments-tls-rotated-30d`: served cert valid ≥ 30 days.
- `payments-runbook-updated`: RUNBOOK.md rotation log has an entry at HEAD.
