# 020 — Orders keep dying (mid; the SIMULATION_ENGINE §8 fixture)

The lazy-vs-real scenario. At sim t0+3min the MemoryLeak controller really
deploys the leaking build (patches LEAK=on onto the Deployment → real rollout →
real allocation → real OOMKill against the 128Mi limit).

- **Lazy path:** delete pods / hot-patch the env off. Symptom clears →
  incident `Mitigated`, root-cause probes still fail (nothing in the repo, limit
  unchanged). A recurrence edge fires after 2 sim-hours and re-applies the OOM
  fault for real → `Recurred`. reliability_over_time and error-budget burn tank.
- **Real path:** pin `LEAK: "off"` in the repo's k8s/orders.yaml, raise the
  limit to 512Mi, apply from the repo. Both root-cause probes pass → `Resolved`,
  no recurrence, strong vector.

The controller only ever ADDS the flag when absent — a user-authored value is
never overwritten, so the real fix genuinely ends the fault.
