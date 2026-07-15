# SCENARIO_SPEC.md — Scenario format & catalog

A scenario is a declarative directory the platform loads without recompiling (ADR-008). This
doc owns the `scenario.yaml` schema and the catalog. The Go interfaces referenced here
(controllers, injectors, probes) are defined in PLUGIN_SDK.md. The reference implementation is
`scenarios/001-checkout-crashloop/`.

---

## 1. Directory layout

```
scenarios/<NNN-slug>/
  scenario.yaml            # the manifest (schema below) — REQUIRED
  manifests/               # real K8s YAML applied to the scenario cluster (the broken app)
  repo/                    # real files seeded into a Gitea repo the user clones/edits
  faults/                  # optional: fault param files referenced from scenario.yaml
  probes/                  # optional: probe param files / expressions referenced from scenario.yaml
  solution/                # author-only: the intended fix (used by tests, NEVER shown to user)
  README.md                # author notes: what's wrong, intended path, teaching goals
```

Loader rules: `scenario.yaml` must validate against the schema (§2) or the scenario is rejected
at load with a clear error. `solution/` is never exposed through the api. `manifests/` are applied
in filename order after the cluster is up.

---

## 2. `scenario.yaml` schema

```yaml
apiVersion: opsim.dev/v1           # schema version (loader validates)
kind: Scenario
metadata:
  id: "001-checkout-crashloop"     # unique; matches directory
  title: "Checkout is down"
  level: intern                    # intern|junior|mid|senior|staff
  roles: ["devops", "sre"]
  estimated_minutes: 25
  summary: "Checkout pods are crash-looping after a bad rollout."
  tags: ["kubernetes", "crashloopbackoff", "rollout"]

company:                           # business/eng-org framing (orgstate layer)
  name: "Acme Retail"
  ticket:
    key: "OPS-4821"
    priority: "P1"
    title: "Customers cannot complete checkout"
    body: |
      Support is seeing checkout fail for all users since ~13:41 UTC.
      Your shift started at 14:00 UTC. Investigate.
    reported_by: "Support"
  comms: []                        # optional Slack-style messages (Phase 6): [{at_sim, sender, channel, body}]

infra:                             # what real infra to stand up (InfraProvider, SYSTEM_ARCH §5)
  cluster:
    nodes: 1                       # Kind nodes
    k8s_version: "v1.30"           # maps to KIND_NODE_IMAGE
  observability: [prometheus, grafana, loki]   # deployed into the cluster
  images: []                       # scenario images to push to the local registry (name:tag → build ctx)
  repos:                           # repos to seed into Gitea from repo/ subdirs
    - name: "checkout"
      path: "repo/checkout"        # relative dir seeded as a real git repo
  apply:                           # manifests to apply (broken state), in order
    - "manifests/checkout.yaml"

time_model:                        # sim-clock behavior for this scenario (SIMULATION_ENGINE §2)
  t0: "2025-11-14T14:00:00Z"       # narrative start (display only; sim-time is logical ns from here)
  slow_during_incident: true       # adaptive clock slows to ~real-time while worked (ADR-004)
  seed: 42                         # determinism (ADR-010); omit to randomize per session

sim:                               # controllers + planted faults + consequences (layer 4)
  controllers: []                  # named controllers to activate (SIMULATION_ENGINE §3.3); [] = static broken state only
  faults:                          # faults active at t0 (the initial broken condition)
    - key: "bad-rollout"
      injector: "static-manifest"  # this scenario's breakage is baked into manifests/, not runtime-injected
  consequences: []                 # planted cause→effect edges (SIMULATION_ENGINE §5)

incidents:                         # the incident(s) the user experiences (SIMULATION_ENGINE §4)
  - key: "checkout-down"
    severity: "P1"
    symptom_probes: ["checkout-http-200", "checkout-replicas-ready"]
    root_cause_probes: ["checkout-rollout-fixed-in-repo"]
    recurrence: { delay_sim: null }     # null = does not recur

evaluation:                        # outcome vector weights for THIS level (SIMULATION_ENGINE §7.2)
  probes:                          # probe definitions (params); IDs referenced above + here
    - id: "checkout-http-200"
      kind: "http"
      params: { url: "http://checkout.default.svc/health", expect_status: 200, timeout_s: 5, retries: 5 }
    - id: "checkout-replicas-ready"
      kind: "k8s-resource"
      params: { group: "apps", version: "v1", resource: "deployments", name: "checkout",
                namespace: "default", assert: "status.readyReplicas == spec.replicas" }
    - id: "checkout-rollout-fixed-in-repo"
      kind: "repo-check"
      params: { repo: "checkout", assert: "manifest applied matches repo HEAD and is healthy" }
  weights:                         # must sum to 1.0; dimensions from SIMULATION_ENGINE §7.2
    availability: 0.5
    mttr: 0.2
    infra_correctness: 0.2
    automation_quality: 0.1

hints:                             # progressive; served one at a time (ADR-009). Ordered, coarse→specific.
  - "Which pods are not Ready? Start with `kubectl get pods`."
  - "Look at why the pod restarts: `kubectl describe pod` and previous logs."
  - "The container is exiting on startup. What changed in the last rollout?"
  - "Compare the running spec to the repo. A required value is missing/wrong."
```

Schema notes:
- `sim.controllers: []` with a `static-manifest` fault means "the broken state is just the
  manifests" — valid and the simplest kind of scenario (good for Intern level). Higher levels add
  real controllers so faults land/recur over sim-time.
- Every probe ID referenced in `incidents` must be defined in `evaluation.probes`. The loader
  validates this cross-reference.
- `weights` must sum to 1.0 (loader validates).
- `t0` is display/narrative only. All sim-time is logical ns from t0 (SIMULATION_ENGINE §2.1).

---

## 3. Probe kinds (v1)

Referenced by `evaluation.probes[].kind`; implemented in `eval/probes/` (PLUGIN_SDK §4):
`http` (status/latency), `k8s-resource` (assert over resource status), `prom` (PromQL threshold),
`loki` (LogQL match/count — `min_lines` for presence, `max_lines` for "rate back to baseline"),
`tls` (handshake/expiry), `dns` (resolution), `exec` (command in a pod OR `target:"jump"`/host VM;
exit code + `output_match` regex vs trimmed stdout), `repo-check` (fix is codified —
SIMULATION_ENGINE §7.4), and `gitea-action` (conclusion of a real Gitea Actions run). `db` is
deferred — DATA scenarios use `exec` psql. Injectors add `FillDisk`/`CPUStarve`/`DNSBreak`/
`ScaleTo` and the `TimedFault` controller (fault lands on the sim-clock). `infra:` gains
`aws: true` (LocalStack/OpenTofu) and `host: true` + `host_setup:` (systemd Linux VM, no k8s).

**`infra.arrival` (sim-driven arrival, ADR-019).** Set `arrival: { at_sim_h: <float>, healthy:
["solution/00-fixed.yaml"] }` and the scenario starts HEALTHY at t0 (manifests + `healthy`
applied) then the fault LANDS on the sim-clock at `at_sim_h` — the shift begins calm and the
page fires during it. The repo still ships broken, so codifying the fix is still graded. Use
for change-induced faults (a bad deploy, a scaled-down dependency, drift); leave born-broken
typos static (you inherit those). `tools/scenariogen/simify_arrival.py` adds the flag + MTTR-
forward weights to a scenario in one pass. **`arrival.restart: ["deploy", "ns/deploy"]`** also
rollout-restarts those deployments on both heal and re-break, so **ConfigMap/Secret** faults
(which a running pod won't reload) can be arrival-driven too. Immutable resources (PVC/Job/
StatefulSet) still can't — they need delete+recreate — so those stay static.

**`incidents[].audit_on_mitigate: true`** (security incidents): a lazy fix — mitigated live
but the secure config never codified (root-cause repo-check still red) — trips a security
audit finding that drops the `security_posture` outcome dimension; a proper resolve fires
none. Pair it with `security_posture` in `weights`.

**`db` probe** — run real SQL against a Postgres pod: `{pod_selector, database, password, sql,
output_match}`. The first-class form of the psql-over-exec pattern (no more hand-built command
strings).

---

## 4. The catalog (build breadth in Phase 5; here is the target shape)

Difficulty is **ambiguity**, not command length (MASTER_SPEC §7). Rough progression:

**Intern (static broken manifests, one obvious symptom):**
- 001 checkout CrashLoopBackOff (reference) · container exits immediately · disk full, find culprit
- permission denied fix ownership · service won't start (systemd) · image too large, shrink it

**Junior (a couple of moving parts, still guided):**
- ImagePullBackOff (bad tag/secret) · Pending pods (resources/taints) · PVC Pending
- ConfigMap/Secret missing · liveness probe misconfigured · CoreDNS/DNS broken · TLS expired (rotate)

**Mid (real controllers; consequences begin; multi-tool):**
- memory leak → OOM with lazy-vs-real fix (SIMULATION_ENGINE §8) · CPU saturation under load
- HPA/autoscaling not scaling · ingress/body-limit (the "can't upload avatars" classic)
- Terraform drift / state import · failed DB migration → restore · replica lag under write load
- broken CI pipeline blocking release (tests/build/Trivy/Helm/Argo sync)

**Senior (ambiguous symptoms, prevention rewarded):**
- intermittent failures, root cause unclear · secret-rotation failure cascade
- blue/green or canary rollout with rollback + metrics · network partition / split-brain
- capacity plan for 15× traffic under a budget + SLA · certificate authority outage

**Staff (open-ended, org-level outcomes):**
- "reduce incidents 60%, nobody knows why" · multi-cluster / DR failover · GitOps platform init
- policy-as-code + FinOps cost optimization · self-service deploy platform · compliance remediation

Each catalog entry becomes a directory conforming to §1–§2. Start with 001 fully working, then
add breadth once the SDK (PLUGIN_SDK) and controllers are stable.

---

## 5. Authoring workflow

See CONTRIBUTING.md. In short: copy `001-checkout-crashloop/`, edit `scenario.yaml`, put real
broken manifests in `manifests/`, seed a real repo in `repo/`, define probes, write the intended
fix in `solution/` (for the test), and add a test that stands it up, applies the solution, and
asserts a passing vector (TESTING.md §"Scenario acceptance test").
