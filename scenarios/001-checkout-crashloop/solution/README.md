# Solution (author-only — never exposed through the api)

Used by the scenario acceptance test (TESTING.md §4): after provisioning, apply this fix and
assert the outcome vector passes and the incident reaches `Resolved`.

## Root cause
The Deployment's `CHECKOUT_MODE` env reads ConfigMap key `mode`, but the ConfigMap only defines
`MODE` (uppercase). `optional: true` means the pod starts with the var empty; the startup check
fails and the container exits 1 → CrashLoopBackOff.

## Intended fix (either is acceptable; the test applies option A)
**A. Point the env at the correct key** — change `configMapKeyRef.key` from `mode` to `MODE` in
`k8s/deployment.yaml`, commit, and roll out. (`fixed-deployment.yaml` in this dir is the patched
Deployment.)

**B. Add the expected key to the ConfigMap** — add `mode: "production"` to `checkout-config`.

Both make `CHECKOUT_MODE` non-empty so nginx starts and serves 200 on `/`.

## What the probes then observe (real state)
- `checkout-replicas-ready`: Deployment `status.readyReplicas == spec.replicas` (2/2).
- `checkout-http-200`: in-cluster GET `http://checkout.default.svc.cluster.local/` returns 200.
- `checkout-fix-in-repo`: the committed `k8s/deployment.yaml` references key `MODE` (fix codified,
  not only hot-patched) — this is what separates a full `Resolved` from a mere live mitigation.

## Acceptance test outline
1. Provision; assert `checkout-http-200` and `checkout-replicas-ready` FAIL (really broken).
2. Apply `fixed-deployment.yaml` (and commit it to the seeded repo to satisfy the repo-check).
3. Assert all three probes pass, incident `Resolved`, and the weighted roll-up passes threshold.
