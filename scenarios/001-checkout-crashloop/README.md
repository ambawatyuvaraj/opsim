# 001 — Checkout is down (reference scenario)

Level: intern. This is the canary scenario (TESTING.md §4). Keep it passing. Copy
its shape when authoring new scenarios (CONTRIBUTING.md).

## What the user experiences
A P1 ticket: checkout is failing for all users after a deploy. In the cluster, the `checkout`
pods are in **CrashLoopBackOff**. Real `kubectl get pods` shows it; `kubectl logs --previous`
shows the container printing a FATAL config error and exiting.

## The real fault (no simulation here — Intern level uses a static broken manifest)
The Deployment reads `CHECKOUT_MODE` from ConfigMap key `mode`, but the ConfigMap only defines
`MODE`. `optional: true` lets the pod start with the var empty; the startup check fails, the
container exits 1, Kubernetes restarts it → CrashLoopBackOff. Classic "someone renamed a config
key in a rollout."

## The intended fix
Repoint the env to key `MODE` (or add `mode` to the ConfigMap), roll out, and commit to the repo.
See `solution/` (author-only).

## Files
```
scenario.yaml            metadata, ticket, infra, incident (symptom + root-cause probes), weights, hints
manifests/checkout.yaml  the broken state applied to the cluster at t0
repo/checkout/           the real repo seeded into Gitea (deployable source; starts broken)
solution/                author-only intended fix + acceptance-test outline (never shown to user)
probes/README.md         probe notes (in-cluster HTTP execution)
faults/                  (empty — static-manifest fault; nothing injected at runtime)
```

## Teaching goals
Read pod status → read previous logs → connect a config reference to the actual config → make and
roll out a real fix → codify it in version control. Scored on availability, MTTR,
infra-correctness, and whether the fix was committed (automation_quality), not on commands typed.

## How this grows into a "sim" scenario
At Intern level nothing evolves over time. The Junior/Mid variants of this pattern add real
controllers (SIMULATION_ENGINE §3.3) so, e.g., the bad config is rolled out *by a controller at a
planted sim-time*, or an unaddressed root cause *recurs* after a sim-delay — same shape, plus
`sim.controllers` and a `recurrence` policy.
