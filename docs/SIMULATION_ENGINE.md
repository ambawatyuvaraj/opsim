# SIMULATION_ENGINE.md — Layer 4, the part that makes us different

This document specifies the simulation engine: the logical clock, the controllers that bridge
sim-time to real infrastructure, the incident model, the consequence graph, fault injection,
and evaluation. Read MASTER_SPEC §2 and ADR-001/004/010 first.

If you implement anything in `backend/internal/sim`, it is specified here.

---

## 1. The core reconciliation (say it again, in mechanism)

Real infra runs in real wall-clock time. The sim advances a *logical* clock. They meet through
**controllers**: reconciliation loops that read sim-time + real state and write real state.

```
              sim-clock (logical)                real infra (wall-clock)
                    |                                     |
             tick advances                        pods really run,
             persisted to DB                      metrics really flow
                    |                                     |
                    +------------ Controller -------------+
                              Reconcile(ctx, World):
                                if sim-time >= plantedThreshold
                                   and real state not-yet-faulted:
                                      mutate REAL infra   ← the whole trick
```

No controller ever emits a fake symptom. It causes the real component to be in the state whose
symptom the user then observes with real tools. Every sim behavior in this codebase must be
expressible as: *which real resource changes, triggered by which sim-time condition.*

---

## 2. The sim-clock

### 2.1 Model
- **Logical time** `SimTime`: nanoseconds since scenario `t0`, stored as int64, persisted.
- **Wall anchor**: `(wallAnchor time.Time, simAnchor SimTime)` — the last point where the two
  were pinned. Current sim-time = `simAnchor + (now - wallAnchor) * rate`.
- **Rate** `rate float64`: sim-seconds per wall-second. **Adaptive** (ADR-004), see §2.3.
- **State**: `running | paused`. Paused when the user is offline *and* no active incident needs
  wall-time to progress. On pause we re-pin the anchor so time doesn't jump on resume.

### 2.2 Persistence
Table `sim_clock` (one row per session): `session_id, sim_anchor_ns, wall_anchor, rate,
state, seed`. The clock is authoritative in Postgres; the in-memory clock is a cache rebuilt
on api start from this row. Never let sim-time regress; on restart, re-pin `wallAnchor = now`
keeping `simAnchor` = last persisted sim-time.

### 2.3 Adaptive rate function
```
rate(world) =
    if activeIncidentBeingWorked(world):        1.0     // ~real-time; real processes need it
    else if userOnline(world):                  60.0    // 1 wall-sec = 1 sim-min (working pace)
    else (user offline, world evolving):         3600.0 // 1 wall-sec = 1 sim-hour (overnight)
    clamped so no single reconcile interval advances sim-time past the NEXT scheduled event
```
The clamp matters: the scheduler (§2.4) must never "skip over" a planted event because a fast
rate jumped the clock past it. Before advancing, compute `nextEventAt`; cap this tick so
`simTimeAfter <= nextEventAt`, fire the event exactly, then continue.

"activeIncidentBeingWorked" = an incident in `Investigating`/`Mitigating` whose scenario has
`time_model.slow_during_incident: true` (most do). This is what makes a rolling deploy or
replication catch-up feel real instead of teleporting.

### 2.4 Scheduler
A single goroutine per session (`sim.Scheduler`) drives the loop:
```
for {
    world  := loadWorld(sessionID)          // snapshot: clock, infra refs, incidents, graph
    if world.Clock.State == paused { waitForResume(); continue }
    next   := earliestScheduledEvent(world) // planted faults, consequence edges, chaos, recurrences
    dt     := computeTick(world, next)      // adaptive rate + clamp (§2.3)
    advance(world.Clock, dt); persist(world.Clock)
    if reached(next) { enqueue(next) }       // to Redis; controllers consume
    reconcileAll(world)                      // run every registered controller once
    sleep(reconcileInterval)                 // e.g. 1s wall
}
```
Events are enqueued to Redis so controller execution is decoupled and observable, and so the
websocket layer can stream "the world just changed" to the UI. `reconcileInterval` ~1s wall.

### 2.5 Determinism (ADR-010)
Every stochastic choice derives from `seed` in `sim_clock`. Fault injectors take
`rng := rand.New(rand.NewSource(seed ^ faultID))`. A replay with the same seed plants the same
faults at the same sim-times. Grading never uses `rng` — see §7.

---

## 3. Controllers

### 3.1 Interface
```go
// backend/internal/sim/controller.go
type Controller interface {
    // Name is stable; used in logs, metrics, and the consequence graph.
    Name() string
    // Reconcile runs once per scheduler tick. It must be idempotent: calling it when the
    // desired real-state already holds is a no-op. It reads sim-time from world.Clock and
    // mutates real infra through world.Infra (the InfraProvider). Never fakes symptoms.
    Reconcile(ctx context.Context, world *World) error
}
```
`World` gives read access to the clock, the org/business state, the incident set, and the
consequence graph, plus `world.Infra` (the `InfraProvider`, MASTER_SPEC §5) to act on real
infra: `Exec`, `ApplyManifest`, `DeleteResource`, `GetPods`, `WriteFileInPod`, `SetCgroup`,
`RunJob`, etc. Controllers are **idempotent** and **safe to run every tick**; they gate on
"is the real state already what sim-time says it should be?"

### 3.2 Registration
A scenario activates controllers by name in `scenario.yaml` (`sim.controllers:`). The engine
instantiates only those, with per-scenario params. Controllers are generic and reusable; the
scenario supplies the *when* and the *what* (targets, thresholds, rates).

### 3.3 Reference controllers (build these; each is a real mutation)

| Controller | Sim trigger | Real mutation (the honest part) |
|---|---|---|
| `CertExpiryController` | sim-time ≥ `expires_at` | Replace the real TLS secret with an expired/self-signed cert (or delete it) so real TLS handshakes fail. Restores when user rotates it correctly. |
| `DiskFillController` | continuous, rate scaled by sim-time × workload | A real sidecar/job writes real bytes into the real PVC/hostPath so `df -h` really climbs; stops when user frees space or fixes rotation. |
| `MemoryLeakController` | continuous after `starts_at` | A real workload allocates real memory (or we lower the container memory limit toward RSS) until real OOMKill occurs. |
| `CPUSaturationController` | at `starts_at` | Real load via cgroup cpu quota tightening or a real busy workload; real Prometheus shows real saturation. |
| `TrafficController` | follows business traffic curve | Runs a **real** load generator (k6/vegeta) against real services at curve-derived RPS; latency/errors are real consequences of real load. |
| `NetworkPartitionController` | at event | Real `tc netem` / iptables rules inside target containers to drop/delay real packets. |
| `DNSFailureController` | at event | Real CoreDNS misconfig / scaled to zero so real name resolution really fails. |
| `SecretRotationController` | at `rotate_at` | Really rotates a dependency's credential so the app's stored secret is really stale until updated. |
| `ReplicaLagController` | under write load | Real replication throttling (or pause) so real replica lag is observable in real metrics. |
| `RecurrenceController` | see §5 | Re-runs a fault injector at a later sim-time when a root cause was not addressed. |

Add controllers as scenarios need them; keep each a real mutation with an idempotent guard.

**Built so far (recorded):** `CertExpiry` (Phase 2 — real secret swap; leaves user-rotated
certs alone via the planted-cert fingerprint), `MemoryLeak` (Phase 3 — really deploys the
leaking build by patching `LEAK=on`; only ever ADDS the env when absent, so a user-authored
value is never overwritten), `Traffic` (Phase 6 — real curl-loop loadgen Deployment scaled
to the 24-hour business curve; ~5 rps per replica). Injectors: `static-manifest`, `KillPod`,
`OOM` (real in-container allocator vs the cgroup limit), `PatchEnv` (real strategic-merge
env rollout — the recurrence workhorse for "the pipeline redeployed your unfixed config").
`RecurrenceController` is realized as consequence edges planted by the incident tracker
(§5.2) rather than a standalone controller — same behavior, one mechanism.

### 3.4 Controller authoring rules
- Idempotent. Gated on real state, not "have I run before." (Survives restarts.)
- Reversible where the scenario expects the user to fix it: define the "healthy" real-state and
  no-op once the user achieves it (this is how a correct fix ends the incident — §4).
- Emit a structured event on every real mutation (`sim_events` table + Redis) so the UI, the
  consequence graph, and the postmortem can reference exactly what happened and when (sim-time).
- Never sleep or block the scheduler; long real operations (a job that fills a disk) run async
  and the controller only observes/steers them.

---

## 4. Incident model

An incident is a **state machine** describing a real problem the user experiences. It separates
what the user sees (symptom) from what is actually wrong (root cause), which is the whole reason
"restart and it comes back" can be modeled.

### 4.1 States
```
Dormant → Triggered → Detected → Investigating → Mitigated → Resolved
                                        �“              ↳ Recurred → Triggered (see §5)
```
- **Dormant**: planted in the scenario, sim-time threshold not yet reached.
- **Triggered**: a controller has applied the real fault; real symptoms now exist.
- **Detected**: the user (or an alert rule) has observed it — e.g. paged, or opened the ticket.
- **Investigating / Mitigating**: user is acting; the adaptive clock slows here (§2.3).
- **Mitigated**: symptom gone (real probes pass) but root cause flag not cleared.
- **Resolved**: symptom gone **and** root cause addressed (see §4.3). Only this ends it cleanly.
- **Recurred**: `Mitigated` without `Resolved`, and sim-time passed the recurrence delay (§5).

### 4.2 Data model
```
incidents: id, session_id, scenario_incident_key, state, symptom_probe_ids[],
           root_cause_key, root_cause_addressed bool, triggered_at_sim, detected_at_sim,
           mitigated_at_sim, resolved_at_sim, recurrence_policy jsonb, severity
```
`symptom_probe_ids` reference eval probes (§7). `root_cause_key` names a condition; whether it's
addressed is decided by a **root-cause probe** distinct from the symptom probe.

### 4.3 Root cause vs symptom (the key mechanic)
Each incident declares two probe sets in `scenario.yaml`:
- `symptom_probes`: is the user-visible problem gone? (e.g. checkout returns 200.)
- `root_cause_probes`: was the actual cause fixed? (e.g. the memory limit was raised / the leak
  patched, not just the pod restarted.)

Transition logic each tick:
```
if symptom_probes all pass:
    if root_cause_probes all pass:  state = Resolved   // clean
    else:                           state = Mitigated  // symptom masked, cause remains
if state == Mitigated and simTime - mitigated_at >= recurrence.delay:
    RecurrenceController re-triggers → state = Recurred → Triggered  // "came back in 3 days"
```
This is why a lazy fix scores worse (§7): it reaches `Mitigated`, not `Resolved`, and likely
recurs, burning more error budget and MTTR.

---

## 5. Consequence graph & recurrence

The world must remember. A user action (or inaction) now can cause a real fault later.

### 5.1 Graph
Directed edges persisted in Postgres:
```
consequences: id, session_id, cause_kind, cause_ref, effect_kind, effect_ref,
              fires_at_sim, fired bool, condition jsonb
```
- `cause_kind`: `user_action | inaction | prior_incident | config_state`.
- `effect_kind`: `trigger_fault | degrade_service | data_loss | audit_finding | slo_breach`.
- `fires_at_sim`: when the effect lands (nil = condition-driven, evaluated each tick).

Examples encoded as edges:
- User deletes a PVC to "fix" a stuck deploy → edge `data_loss` firing immediately on the real
  volume; and a later `audit_finding` at next sim "review."
- User disables auth to make a deploy pass → edge `audit_finding` (public endpoint) at the next
  security review sim-time; score penalty applied when it fires.
- User leaves a cert unrotated → the `CertExpiryController` threshold is itself a consequence
  edge; firing = real TLS break weeks later.
- User "restarts Redis" (mitigate, not resolve) → `RecurrenceController` edge fires the real
  fault again after `recurrence.delay`.

### 5.2 How edges get created
Two sources: (a) **planted** in `scenario.yaml` (author says "if they do X, then Y later"), and
(b) **emitted by controllers/incident transitions** at runtime (e.g. a `Mitigated` incident
schedules its own recurrence edge). The scheduler treats unfired edges as scheduled events
(§2.4) so the clamp guarantees they aren't skipped.

### 5.3 Cross-session persistence
Because edges live in Postgres and controllers gate on real state, closing the browser and
returning days later (wall or sim) preserves consequences. On resume, the scheduler loads
unfired edges and reconciles; anything whose sim-time has passed fires in order.

---

## 6. Fault injection primitives (real chaos, no mocks)

Injectors are the low-level real mutations controllers use. All operate on real infra via the
`InfraProvider`. Each is seeded (§2.5) and idempotent.

| Injector | Mechanism (real) |
|---|---|
| `KillPod` | `kubectl delete pod` / SIGKILL PID 1 in the real container. |
| `OOM` | Lower container memory limit toward live RSS, or run a real allocator, until real OOMKill. |
| `CPUStarve` | Tighten cgroup `cpu.max`, or start a real CPU-bound process. |
| `FillDisk` | Real `dd`/append job writing to the real volume until threshold. |
| `NetLatency` / `NetPartition` | `tc qdisc netem delay/loss`, or iptables DROP between real endpoints. |
| `DNSBreak` | Scale/patch real CoreDNS; or inject bad `/etc/resolv.conf` in target. |
| `ExpireCert` | Swap real secret for a real expired cert (openssl-generated at build). |
| `CorruptImage` | Point a Deployment at a real bad tag in the local registry. |
| `MigrationFail` | Run a real DB migration that really fails against real Postgres. |
| `QuotaExhaust` | Apply a real ResourceQuota that real workloads then really hit. |
| `ClockSkew` | Skew time inside a target container (real `date`/libfaketime in that container only). |

`ClockSkew` note: skew is applied *inside a target container*, never to the host or the
sim-clock — the sim-clock is logical and separate. Keep that boundary clean.

---

## 7. Evaluation — the outcome vector (ADR-007)

Grading reads real infra through **probes** and produces an **outcome vector**, not a boolean.

### 7.1 Probes
```go
type Probe interface {
    ID() string
    // Run executes a real check against real infra and returns a normalized result.
    // Must use retries + explicit timeout; never flake on wall-clock jitter.
    Run(ctx context.Context, world *World) (ProbeResult, error)
}
type ProbeResult struct { OK bool; Value float64; Detail string; ObservedAtSim SimTime }
```
Probe kinds (all real): HTTP status/latency against a real service; `kubectl`-style resource
status (availableReplicas == desired); PromQL query against the real Prometheus; log match in
real Loki (correlation IDs); DB query against real Postgres; TLS handshake; DNS resolution;
file/df check via exec. Scenarios reference probes by ID and supply params + thresholds.

### 7.2 The vector
Every scenario is scored on a subset of:
```
availability            % of eval window symptom-free (from symptom probes over sim-time)
mttr                    sim-time from Triggered→Resolved (or →Mitigated, penalized)
error_budget_burn       fraction of the scenario's SLO error budget consumed
deployment_success      real deploys that reached Ready / total attempts
infra_correctness       real desired-state assertions passed (manifests/terraform state)
security_posture        audit findings from consequence edges (auth disabled, secrets exposed)
cost_estimate           illustrative $ from the resources the user's solution provisions
automation_quality      did they script/codify the fix vs one-off manual (see §7.4)
maintainability         heuristics: hardcoded secrets, missing probes/limits, drift left behind
reliability_over_time   did it stay fixed across recurrence windows (Resolved not Mitigated)
```
`scenario.yaml` declares weights per dimension for its level (Intern scenarios weight
availability/correctness; Staff scenarios weight reliability_over_time/cost/security). The final
score is a weighted roll-up **plus** the raw vector shown to the user — the vector is the point,
the single number is a convenience.

**Normalization (recorded Phase 1; extend per-dimension as later phases land).** Every
dimension is normalized to [0,1]; the roll-up is the weighted sum; a roll-up ≥ **0.7**
(`eval.PassThreshold`) counts as a passing run for acceptance tests. Phase-1 formulas:
`availability` = fraction of symptom-probe observations that passed over the session;
`mttr` = 1.0 if the symptoms first ALL cleared within `metadata.estimated_minutes`, decaying
linearly to 0 at 3× the estimate (0 while never cleared); `infra_correctness` = fraction of
state-assertion probes (k8s-resource, exec, tls, dns, prom, loki, db) passing at the
latest observation. **Scoring v2 (final review):** `availability` is TIME-WEIGHTED over the
expected shift (estimated_minutes) with the last observed state projected forward — a 2-min
diagnosis in a 25-min shift that then holds green scores ~0.92, not "N of M green rounds";
`deployment_success` = ready deployments / total in the namespace (live);
`cost_estimate` = 1 while the solution's illustrative provisioned cost (Σ container
cpu-milli + memory-Mi × replicas) ≤ `evaluation.cost_budget`, linear penalty above (labeled
illustrative — MASTER_SPEC §6); `maintainability` = mean of computed hygiene signals (fix
codified via repo-check, resource limits present, no plaintext secret introduced). Signals
the session can't measure a given round fall back to a documented proxy, never to 0 — IaC stories assert terraform-created cloud state via exec; `automation_quality` = fraction of
repo-check probes passing at the latest observation. Sim-clock-aware refinements (error-budget
burn over sim windows, reliability_over_time across recurrence) arrive with Phases 2–3.

### 7.3 When evaluation runs
Continuously (each tick updates availability/error-budget from probe history) and on explicit
"submit"/"end shift." Because it's outcome-based over sim-time, the user cannot game it by
typing a magic command; they have to make and keep the real system healthy.

### 7.4 Automation-quality signal (real, not vibes)
Detect whether the fix is codified: was the change committed to the Gitea repo? Does re-running
the scenario's "reapply" step reproduce the healthy state from the repo (i.e. the fix is in
version control, not just live-edited)? Did they add a probe/alert/runbook? These are real
checks against the real repo and real infra, not self-report.

---

## 8. Worked example — memory leak with a lazy fix vs a real fix

Scenario plants: `MemoryLeakController` starts at sim `t0+2h`; symptom probe = checkout p99 <
800ms and no OOMKills in 10 real min; root-cause probe = container memory limit ≥ 512Mi AND the
leak-patch commit present in repo; recurrence delay = sim 3 days.

- **Lazy path:** user sees OOMKills, `kubectl delete pod`. Symptom clears → `Mitigated`. Root
  cause probe fails (limit unchanged, no patch). At sim `t+3d`, `RecurrenceController` re-runs
  `OOM`; incident → `Recurred`. Vector: low `reliability_over_time`, higher `error_budget_burn`
  and `mttr`, `automation_quality` = 0.
- **Real path:** user raises the limit *and* commits the patch to the repo. Both probe sets
  pass → `Resolved`. No recurrence. Vector strong across the board.

Both paths are real infra states produced by real controllers. Nothing is scripted narration.

---

## 9. What to build first (maps to IMPLEMENTATION_PLAN Phase 2–3)

1. `Clock` + `Scheduler` with adaptive rate, persistence, pause/resume, the §2.4 clamp. Unit-test
   by injecting a fake wall-clock and asserting sim-time + event ordering.
2. `Controller` interface + `CertExpiryController` end to end against the reference scenario's
   cluster: prove a real TLS break lands at a planted sim-time and clears on real rotation.
3. Incident state machine + root-cause/symptom probes + one recurrence via `RecurrenceController`.
4. Consequence graph persistence + resume-across-restart test (fire an edge after a simulated
   restart).
5. Outcome-vector scorer reading real probes, with the §8 memory-leak scenario as the test
   fixture for lazy-vs-real scoring.

Testing patterns for all of this: `docs/TESTING.md` (§ "Testing a simulation").
