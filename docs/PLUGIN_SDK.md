# PLUGIN_SDK.md — Extension interfaces

This is the contract for extending the platform with new simulation behavior and new evaluation
checks. Scenarios (SCENARIO_SPEC) are *declarative* and need no code for the common case; this
SDK is for adding new **generic, reusable** capabilities that scenarios then reference by name.

Golden rule: every controller/injector produces a **real** mutation of real
infra. Nothing here may fake a symptom.

---

## 1. Extension points (v1)

1. **Controllers** — bridge sim-time → real infra (SIMULATION_ENGINE §3).
2. **Fault injectors** — the low-level real mutations controllers use (SIMULATION_ENGINE §6).
3. **Probes** — real checks producing normalized results for evaluation (SIMULATION_ENGINE §7).
4. **Mentor** — the hint/guidance provider (ADR-009); deterministic default, model-backed later.

All four are registered in-process for v1 (compiled into the binary). Out-of-process/WASM
plugins are a future extension; keep the registries the single source of truth so that swap is
mechanical later.

---

## 2. Controller SDK

```go
package sim

type Controller interface {
    Name() string
    Reconcile(ctx context.Context, world *World) error   // idempotent; gates on real state
}

// Controllers are constructed from scenario params via a factory registered by name.
type ControllerFactory func(params map[string]any) (Controller, error)

func RegisterController(name string, f ControllerFactory)  // called in init() of each controller file
```

`World` (read the clock, org state, incidents, graph) exposes `world.Infra` (the InfraProvider,
SYSTEM_ARCHITECTURE §5) for real mutations and `world.Emit(event)` to record a `sim_event`.

**Authoring checklist (enforced by review + tests):**
- Idempotent: safe to call every tick; no-op when real state already matches the sim-time-implied
  state. Never keyed on "have I run before" (must survive restarts).
- Gate reads on **real** infra, not internal flags, for the "should the fault exist now?" check.
- Define the healthy/target state so a correct user fix makes `Reconcile` a no-op (this is how a
  fix resolves the incident — SIMULATION_ENGINE §4.3).
- Emit a `sim_event` on every real mutation (controller name, target, kind, detail, sim-time).
- Never block the scheduler: kick long real operations to `world.Infra.RunJob` and observe.

**Skeleton:**
```go
func init() { RegisterController("CertExpiry", newCertExpiry) }

type certExpiry struct{ secret, ns string; expiresAt SimTime }

func newCertExpiry(p map[string]any) (Controller, error) { /* parse params */ }

func (c *certExpiry) Name() string { return "CertExpiry" }

func (c *certExpiry) Reconcile(ctx context.Context, w *World) error {
    if w.Clock.Now() < c.expiresAt { return nil }        // sim-time gate
    cur, err := w.Infra.GetResource(ctx, w.Cluster, secretRef(c.ns, c.secret))
    if err != nil { return err }
    if certAlreadyExpired(cur) { return nil }            // idempotent: real state already faulted
    if err := w.Infra.ApplyManifest(ctx, w.Cluster, expiredSecretYAML(c.ns, c.secret)); err != nil {
        return err
    }
    w.Emit(Event{Controller: c.Name(), Kind: "cert-expired", Target: c.secret, SimTime: w.Clock.Now()})
    return nil
}
```

---

## 3. Fault injector SDK

Injectors are the reusable real mutations. They are seeded (SIMULATION_ENGINE §2.5) and idempotent.

```go
type Injector interface {
    Name() string
    Apply(ctx context.Context, w *World, params map[string]any) error   // cause the real fault
    Revert(ctx context.Context, w *World, params map[string]any) error  // optional: undo (for recurrence off)
}
func RegisterInjector(name string, i Injector)
```
Built-ins to implement (SIMULATION_ENGINE §6): `KillPod`, `OOM`, `CPUStarve`, `FillDisk`,
`NetLatency`, `NetPartition`, `DNSBreak`, `ExpireCert`, `CorruptImage`, `MigrationFail`,
`QuotaExhaust`, `ClockSkew`, plus the sentinel `static-manifest` (no-op injector meaning "the
breakage is in the applied manifests," used by simple scenarios).

Injectors mutate through `world.Infra` only. `ClockSkew` skews time **inside a target container**,
never the host or the sim-clock (keep that boundary — SIMULATION_ENGINE §6).

---

## 4. Probe SDK

```go
type Probe interface {
    ID() string
    Run(ctx context.Context, w *World) (ProbeResult, error)   // real check; retries + timeout
}
type ProbeResult struct { OK bool; Value float64; Detail string; ObservedAtSim SimTime }

type ProbeFactory func(id string, params map[string]any) (Probe, error)
func RegisterProbe(kind string, f ProbeFactory)   // kind e.g. "http","k8s-resource","prom",...
```
Implement the v1 kinds in `eval/probes/`: `http`, `k8s-resource`, `prom`, `loki`, `db`, `tls`,
`dns`, `exec`, `repo-check` (SCENARIO_SPEC §3). Rules:
**Status (recorded final review + improvements round):** implemented — `http`, `k8s-resource`,
`prom` (PromQL instant query vs threshold, via probe pod), `loki` (LogQL line count over a
window; `min_lines` asserts presence, `max_lines` asserts absence/low-rate — a green-gate for
"error rate back to baseline"), `tls`, `dns` (real getent from the probe pod; `expect_fail` for
broken-DNS scenarios), `exec` (real command in a target pod OR `target:"jump"` for the host/VM;
exit code + `output_match` regex — matched against TRIMMED stdout so anchored `^N$` patterns
survive a command's trailing newline), `repo-check`, and `gitea-action` (asserts the conclusion
of a REAL Gitea Actions run — the CI green-gate, backed by `infra.GiteaRunStatus`). **`db` is
deferred** — DATA scenarios use `exec` psql instead. The validator's known-kinds set is wired
from the eval registry at boot (`scenario.SetKnownProbeKinds(eval.RegisteredKinds()...)`), so an
unimplemented kind fails at scenario load, never at session start.

**Injectors (`sim/`):** `static-manifest`, `KillPod`, `OOM`, `PatchEnv`, plus the
improvements-round set — `FillDisk` (real bytes to a real volume), `CPUStarve` (real
setsid-detached busy loops, argv-marked for clean kill), `DNSBreak` (scales CoreDNS to zero),
`ScaleTo` (real replica change). **Controllers:** `CertExpiry`, `MemoryLeak`, `Traffic`, and
`TimedFault` — the generic sim-ification primitive that applies any injector at a planted
sim-time so a fault LANDS on the clock instead of being broken at t0.

**Infra options (scenario.yaml `infra:`):** `aws: true` (per-session LocalStack for
OpenTofu/IaC stories), `host: true` + `host_setup: <script>` (a systemd Debian VM instead of a
Kind cluster — Linux host scenarios; the terminal attaches to the VM and `exec target:"jump"`
runs there). **Solution conventions** the acceptance harness understands: `solution/*.yaml`
(kubectl apply, delete-then-apply for immutables), `solution/*.sh` (run with KUBECONFIG, or
inside the host VM for host scenarios), `solution/repo-fix/<repo>/**` (committed to the seeded
repo for repo-check credit), `solution/tf/*` (OpenTofu applied in the jump box), and
`solution/expert.md` (post-shift Review "what an expert did").
- Always real. `http` really requests the real service; `prom` really queries the real Prometheus.
- Always bounded: honor `ctx` timeout and the `retries`/`timeout_s` params; never flake on jitter.
- `k8s-resource` supports a small assertion DSL over the resource JSON (e.g.
  `status.readyReplicas == spec.replicas`). Keep it tiny and documented here as it grows.
- `repo-check` inspects the real Gitea repo + real cluster to decide if the fix is codified
  (SIMULATION_ENGINE §7.4). Define its assertions here as they're added.
  **Assertions defined so far (Phase 1):** params `repo` (seeded repo name), `file` (path in
  repo), `must_match` (RE2 regex the file content at HEAD must match). The probe does a real
  shallow clone of HEAD via the platform's authenticated URL (`CloneURLWithAuth`).
- `http` extra param `in_cluster: true`: the request is executed from INSIDE the scenario
  cluster by exec'ing real curl in the platform probe pod (`opsim-system/opsim-probe`,
  deployed at provision time) — ClusterIP services aren't reachable from the api's netns.
- `k8s-resource` assertion DSL (kept tiny by design): `<path> <op> <path|literal>` where
  path is dot-separated from the resource JSON root and op ∈ {==, !=, >=, <=, >, <}.
  Numeric comparison when both sides parse as numbers, else string equality; a missing left
  path compares as 0 against numeric right-hand sides (absent `status.readyReplicas` = 0).

---

## 5. Mentor SDK (ADR-009)

```go
type Mentor interface {
    // NextHint returns the next progressive hint for an incident, given how many have been shown.
    NextHint(ctx context.Context, w *World, incidentKey string, shown int) (string, bool, error)
}
```
Default (`StaticMentor`): returns `hints[shown]` from `scenario.yaml`, never the answer, `false`
when exhausted. Phase 7 `ModelMentor`: same interface, backed by a model, still refusing to hand
over the solution and still Socratic. The rest of the system depends only on the interface.

---

## 6. Registration & discovery

Each controller/injector/probe file calls its `Register*` in `init()`. `cmd/api/main.go` imports
the packages so inits run. `scenario.yaml` references capabilities by the registered name; the
loader validates that every referenced name exists at load time and fails fast otherwise.

Versioning: capability names are stable. Changing a controller's params is a breaking change;
add a new name (`CertExpiry` → `CertExpiryV2`) rather than silently changing behavior, and note
it in SIMULATION_ENGINE §3.3.

---

## 7. Testing an extension (see TESTING.md)

Every new controller ships with a test that: constructs it with params, drives a **fake wall-clock**
so sim-time crosses the trigger, and asserts the **real** infra changed (against `FakeProvider`
for unit scope, or a real Kind cluster behind the `integration` build tag). Every new probe ships
with a test asserting correct OK/Value and retry/timeout behavior. No extension merges without
these.
