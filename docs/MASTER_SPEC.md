# MASTER_SPEC.md — Source of truth

This is the top of the document hierarchy. When docs disagree, this wins. It defines what
we are building, what we are explicitly not building yet, and the decisions that everything
else depends on.

---

## 1. Vision

Pilots don't learn to fly by reading manuals; they fly simulators. There is no equivalent
for operations engineering. Existing platforms stop at "run this `kubectl` command." Real
work is nothing like that: you inherit infrastructure you didn't build, a ticket describes a
symptom not a cause, several tools are involved, your fix has consequences, and the world
keeps moving whether or not you're paying attention.

**opsim** puts a user inside a fictional engineering organization. They don't complete
isolated exercises; they join a company, inherit its infrastructure and its technical debt,
get paged, investigate real incidents against real systems, ship changes, and live with the
results over simulated time. It should feel like your first day as a DevOps/SRE engineer —
and keep challenging experienced engineers with realistic production pressure.

The product is **simulation-based, not challenge-based.** The distinction:

| Challenge-based (what we are NOT) | Simulation-based (what we ARE) |
|---|---|
| "Create a Deployment." | "Ticket #4821: users can't upload avatars. Investigate." |
| Problem → run command → correct | Company → infra → users → incidents → your actions → consequences |
| Clean lab, reset each time | Persistent world with inherited state and drift |
| Grades the command | Grades the outcome (availability, MTTR, error budget, cost, security) |

---

## 2. The four layers (mental model for the whole system)

Everything in the codebase belongs to exactly one of these layers. Keep them separated.

1. **Business layer** — customers, traffic curves, releases, revenue impact, SLAs/SLOs,
   deadlines. Drives *why* things matter and *when* pressure arrives. Pure model + state.
2. **Engineering-org layer** — Git repos (in Gitea), CI/CD, backlog/tickets, runbooks,
   Slack-style messages, PRs. The *interface* the user works through.
3. **Production-infra layer** — the real stuff: Kind clusters, containers, Postgres/Redis/
   queues, object storage (MinIO), DNS, ingress, Prometheus/Grafana/Loki. Real symptoms live
   here.
4. **Simulation engine** — the clock, controllers, incident state machines, the consequence
   graph, fault injection, and evaluation. **This is the layer that makes us different.**
   Most platforms have layers 1–3 (or fake versions of them) and nothing of layer 4.

`docs/SIMULATION_ENGINE.md` owns layer 4 in full. `docs/SYSTEM_ARCHITECTURE.md` owns how the
four layers are wired into running processes.

---

## 3. Scope — phased, and honest about it

We build in phases. Each phase is independently runnable and demoable. The point of phasing
is not to defer the vision but to always have something that works. Detailed backlog:
`docs/IMPLEMENTATION_PLAN.md`.

- **Phase 0 — Skeleton that boots.** `docker compose up` brings up api, web, postgres, redis,
  gitea, registry. Health checks green. No scenarios yet. Proves the stack.
- **Phase 1 — One real scenario, real-time only.** The api provisions a real Kind cluster,
  applies the (broken) `001-checkout-crashloop` manifests, brokers a real browser terminal
  into a jump container, the user fixes it, the evaluator scores real cluster state. **No sim
  clock yet.** This is the first genuinely valuable build.
- **Phase 2 — The sim clock + first controller.** Introduce the logical clock, its adaptive
  rate, persistence, pause/resume, and ONE controller (`CertExpiryController`) proving a
  consequence lands on real infra at a later sim-time. This is where "both, now" becomes real.
- **Phase 3 — Incident model + consequence graph.** Root-cause vs symptom; recurrence
  ("came back in 3 days"); persisted consequences across sessions; the outcome-vector scorer.
- **Phase 4 — The workspace UI.** Tickets, infra diagram, live dashboards (real Grafana/
  Prometheus embedded/proxied), file explorer + editor over the Gitea repo, hints, leaderboard.
- **Phase 5 — Scenario SDK + catalog breadth.** Harden the authoring format and the
  controller/fault/probe interfaces; grow the catalog across Intern→Staff (SCENARIO_SPEC §4).
- **Phase 6 — Living-world features.** Traffic generator tied to the business layer, chaos
  injection on a schedule, project-scale (multi-session) work, Slack-style comms, postmortems.
- **Phase 7 — Deferred integrations.** AI Mentor (real model), broader tool packs (Terraform/
  Ansible/Argo/Vault/Kafka), community distribution.

If you are tempted to build a Phase-6 feature during Phase 2, don't. Keep the seam clean and
move on.

---

## 4. Architecture Decision Records

Each ADR is a decision we've committed to. Changing one is allowed but must be a deliberate
edit here with rationale, not a drift in code.

### ADR-001 — Simulation drives real infrastructure via controllers
**Decision.** The sim engine never fakes symptoms. It runs controllers that mutate real infra
state when the sim-clock crosses thresholds. **Status: accepted, foundational.** See
SIMULATION_ENGINE §3–§4. Consequence: sim behavior is always expressed as "which real bytes/
resources/objects change, and when." Rejected alternative: a mock/inventory model of infra
(discarded — it defeats the product's entire premise).

### ADR-002 — Kubernetes is Kind (Kubernetes-in-Docker)
**Decision.** Local clusters are Kind, created by the api through the Docker socket. **Accepted.**
Rationale: Kind runs K8s nodes as containers on the same Docker daemon as everything else, so
the whole system is one `docker compose`-shaped environment with no VM layer. Rejected:
minikube (heavier, VM-oriented), k3s-in-a-VM (extra virtualization), managed cloud (violates
local-only). Note: per-scenario clusters are created/destroyed on demand; a scenario declares
its cluster topology in `scenario.yaml`.

### ADR-003 — Local-only, single Docker host, for v1
**Decision.** No hosted mode. One user, one machine, `docker compose up`. **Accepted.**
Consequence: we may use the Docker socket freely (root-equivalent locally) but must design
interfaces so a future hosted mode is not precluded (no assumptions that "the cluster is on
localhost" leak into domain logic; go through an `InfraProvider` abstraction — SYSTEM_ARCH §5).

### ADR-004 — Adaptive sim-clock (fast-forward when idle, ~real-time during active incidents)
**Decision.** The sim-clock rate is not constant. It fast-forwards during "downtime" (nothing
the user is actively working) and slows toward real-time while an incident is being actively
worked, because some real processes (rolling deploys, replication) take the real time they take.
**Accepted.** Rationale: resolves most real-vs-sim friction and mirrors "nothing happens
overnight, then your shift starts." Details + the rate function: SIMULATION_ENGINE §2.

### ADR-005 — Go backend, React/TS frontend, Postgres, Redis, Gitea
**Decision.** As stated. **Accepted.** Rationale: Go for concurrency + the k8s/client-go
ecosystem the sim engine leans on; React/TS for a workspace-grade UI; Postgres for relational
world-state and the consequence graph; Redis for the scheduler queue and websocket fanout;
Gitea for real Git the user pushes to. Rejected: an all-in-one framework (couples layers we
want separable). Frontend state/lib specifics: FRONTEND_SPEC §2.

### ADR-006 — Real shell access is brokered, never emulated
**Decision.** The browser terminal is a real PTY in a real jump container reachable over WS.
**Accepted.** The user runs real binaries against real infra. Rejected: a command-emulator
that pattern-matches input (fake, and impossible to keep honest). Security note: the jump
container is scoped to the active scenario's cluster only.

### ADR-007 — Evaluation is outcome-based, computed from real probes
**Decision.** Scoring reads real infra via probes and produces an outcome vector (availability,
MTTR, error-budget burn, deployment success, security posture, cost estimate, automation
quality, maintainability). Scenarios declare which probes and thresholds. **Accepted.** No
"did they type the right command" grading. Details: SIMULATION_ENGINE §7.

### ADR-008 — Scenarios are declarative directories, not code baked into the app
**Decision.** A scenario is a directory (`scenario.yaml` + manifests + repo + faults + probes),
loadable without recompiling the platform. **Accepted.** This is what makes content authoring
and a future marketplace possible. Format: SCENARIO_SPEC; interfaces: PLUGIN_SDK.

### ADR-009 — AI Mentor is deferred behind an interface
**Decision.** Ship a `Mentor` interface with a deterministic, no-LLM default (progressive hints
from `scenario.yaml`). A model-backed implementation is Phase 7. **Accepted.** Rationale: keeps
the core free to run with zero API keys and zero cost, matching the "no hosted keys" principle
for the learning content; the mentor is an enhancement, not a dependency.
**Phase 7 note (recorded):** `ModelMentor` ships behind the same interface, speaking the
OpenAI-compatible chat API — which includes fully local runtimes (Ollama/vLLM), so even the
enhanced mentor can run keyless. Enabled only via `OPSIM_MENTOR_URL/_MODEL/_KEY`; every
failure silently falls back to Static. Socratic-only system prompt; never reveals the fix.

### ADR-018 — Observability UI: live metric panels, NOT an embedded Grafana SPA
**Decision.** The workspace surfaces cluster telemetry through (a) the Telemetry tab — a live
PromQL/LogQL console over the real in-cluster Prometheus/Loki via the api passthrough — and (b)
the Dashboards tab — a live auto-refreshing mini-dashboard (per-pod memory/CPU tiles) over the
same passthrough. It does NOT embed the Grafana SPA in an iframe. **Accepted (content pass).**
Rationale: Grafana served through the Kubernetes API-server service-proxy cannot resolve its own
sub-path application assets — `serve_from_sub_path=true` redirect-loops, `=false` fails to load
its JS/CSS (both verified in a browser). Rather than ship a broken iframe, the observability
capability is delivered by rendering the metrics that matter directly (JSON queries work fine
through the proxy; the full Grafana SPA does not). Real Grafana with provisioned datasources is
still deployed for anyone who port-forwards to it.

### ADR-013 — Sim-ification primitives: TimedFault + real fault injectors
**Decision.** A generic `TimedFault` controller applies any registered injector at a
planted sim-time, turning static-at-t0 scenarios into ones whose fault LANDS on the
sim-clock. New real injectors: FillDisk (real bytes to a real volume), CPUStarve (real
busy loops), DNSBreak (scales CoreDNS to zero), ScaleTo (real replica change). **Accepted.**
Rationale: the layer-4 machinery existed but almost no content used it (review finding #3).

### ADR-014 — Linux host scenarios run in a systemd VM, not Kubernetes
**Decision.** `infra.host: true` provisions a privileged systemd Debian container
(cgroupns=host) instead of a Kind cluster; the workspace terminal attaches there and
`infra.host_setup` establishes the broken state. Exec probes/solutions target the VM.
**Accepted.** Rationale: "DevOps engineer who can't debug a VM isn't one" (review #5). The
privilege posture matches the Docker socket (local, single-user, never networked).

### ADR-015 — Real CI via Gitea Actions
**Decision.** Gitea Actions is enabled; the api registers + starts one `act_runner` at boot
(token from the gitea CLI, host Docker socket for job containers). A `gitea-action` probe
grades the real run conclusion. **Accepted.** Rationale: REL was release-flavored Kubernetes
with no pipelines (review #6); Gitea 1.22 ships Actions, so this was one integration away.

### ADR-016 — Scoring v2: time-weighted availability + computed hygiene dimensions
**Decision.** `availability` integrates symptom-free time over the expected shift (last
state projected forward) instead of counting green rounds; `cost_estimate`,
`deployment_success`, `maintainability` are computed from live infra + repo signals
(previously declared-but-unimplemented). **Accepted.** Rationale: review #7.

### ADR-017 — Teaching loop: transcript + written postmortem
**Decision.** Terminal input is captured per command into a transcript; a post-shift Review
requires the user to WRITE a postmortem and reveals author `expert.md` notes. **Accepted.**
Rationale: practice without feedback plateaus at mid-level (review #8).

### ADR-019 — Generic sim-arrival: `infra.arrival` turns any incident sim-driven
**Decision.** A scenario sets `infra.arrival{at_sim_h, healthy[]}`. The provisioner applies
the broken `manifests/` then the `healthy` manifests on top (calm at t0); `startSim`
synthesizes a `TimedFault[ApplyManifest]` that re-applies the concatenated broken manifests
at `at_sim_h`. The repo stays broken, so the codify-the-fix root-cause scoring is unchanged.
Converting a static scenario is a one-flag post-processor edit (`tools/scenariogen/simify_arrival.py`),
which also swaps to MTTR-forward weights (arrival faults dominate raw availability, so reward
fast correct diagnosis + codification instead). **Accepted.** Rationale: making a scenario
sim-driven previously meant hand-authoring a baseline + controller; this is the reusable
mechanism (§0 "the sim decides WHEN a fault exists"). Applied to change-induced Deployment/
Service-spec statics; **born-broken** typos stay inherited tickets — realistic onboarding/audit
work, not every fault "arrives." Immutable-resource and ConfigMap-only faults are excluded
(apply-on-top can't heal/re-break them).

### ADR-019a — Arrival restart-mode + `audit_on_mitigate` + `db` probe + orphan reaper
**Decision (gap-close addendum).** (1) `ApplyManifest` gains a `restart` param and
`infra.arrival.restart` rollout-restarts the consuming deployments on heal + re-break, so
**ConfigMap/Secret** faults land on the clock (7 converted, acceptance-verified); immutable
resources (PVC/Job/StatefulSet) stay static — apply-on-top can't recreate them. (2)
`incidents[].audit_on_mitigate` fires a scored `audit_finding` consequence when a security
incident is mitigated-not-resolved, so `security_posture` (previously weighted by zero
scenarios) discriminates a lazy fix from a codified one — wired into 013-secret-key. (3) A
first-class `db` probe replaces hand-rolled psql-over-exec strings. (4) A periodic reaper
(`ReapLoop`, `OPSIM_REAP_INTERVAL_MIN`) destroys orphaned clusters — conservative: never on a
DB error, only clusters with no active session row. (5) The mentor auto-detects a local Ollama
and logs the active mode (was a silent fallback). **Accepted.** Rationale: closes the honest
gaps surfaced in review — the arrival mechanism was narrower than "generic," the new engine
code was acceptance-only (now fake-clock unit-tested), and security_posture was dead surface.

### ADR-020 — Start/stop infra: api session-teardown + standalone `opsimctl` platform panel
**Decision.** Two surfaces. (1) The console's `SystemControl` calls `POST /api/admin/teardown-all`
→ the provider reaps ALL per-session infra (every `opsim-*` Kind cluster + jump/aws/host
containers; the shared act-runner is left up), with live counts from `GET /api/admin/infra-status`.
(2) `opsimctl` (stdlib-only Go, `backend/cmd/opsimctl`, `opsim panel`) is a control page on
`127.0.0.1:8090` that shells `docker compose up/down/restart/ps` to start/stop the whole
platform. **Accepted.** Rationale: session teardown belongs in the api (it already owns that
infra via the Docker socket); platform start/stop CANNOT (a UI served by the stack can't stop
the stack), so it is a separate process — the only correct topology, stdlib-only to stay lazy.

### ADR-012 — IaC is OpenTofu (Apache-2.0), not Terraform (BSL)
**Decision.** IaC stories use OpenTofu; the jump image ships `tofu` with a `terraform`
symlink so tickets, docs, and habits that say "terraform" still work. **Accepted (final
review).** Rationale: an open-source project should not ship a BUSL-1.1 binary in its
default image; OpenTofu is a drop-in fork with the same HCL, same provider protocol, and
resolves `hashicorp/aws` from registry.opentofu.org. The LocalStack sandbox is unaffected.

### ADR-011 — Host-first delivery: installable simulator, local browser console
**Decision.** opsim ships as an installable simulator for any Linux machine: `install.sh`
puts an `opsim` launcher on PATH; `opsim up` checks prerequisites (Docker), builds and
starts everything itself, and opens the console in the LOCAL browser. Working an incident
from the host's own terminal is first-class: `opsim shell` attaches a real shell to the
session's jump box, and `opsim kubeconfig` exports a host-usable kubeconfig so the user's
own kubectl/k9s work against the scenario cluster. **Accepted (recorded Phase 2).**
Rationale: the product is a simulator you install in your machine/VM, not a webapp; the
browser UI is the local console (same pattern as Grafana/Jupyter), never a hosted service.
Evaluation reads real cluster state, so it is indifferent to which surface the user works
from. Rejected: hosted delivery (violates ADR-003); browser-only workflow (the terminal
on the user's machine must be a peer, not an afterthought).

### ADR-010 — Determinism via seeds
**Decision.** The sim-clock and every fault injector derive from a per-session seed persisted in
Postgres, so a session is reproducible and a scenario replay injects the same faults at the same
sim-times. **Accepted.** Evaluation tolerates real-world timing via retried probes with timeouts,
never via randomness in grading.

---

## 5. Module boundaries (who owns what; enforce these)

- **`backend/internal/sim`** — the sim engine: clock, scheduler, controllers, incident state
  machines, consequence graph, fault injectors. Owns ADR-001/004/010. Must not contain HTTP
  handlers or UI concerns.
- **`backend/internal/infra`** — the `InfraProvider` abstraction and its Kind/Docker
  implementation: create/destroy clusters, exec into containers, apply manifests, open PTYs.
  Owns ADR-002/003/006. The only package allowed to touch the Docker socket / client-go.
- **`backend/internal/scenario`** — load/validate scenario directories, resolve them into an
  infra spec + fault set + probe set + repo seed. Owns ADR-008. Depends on `infra` and `sim`
  via interfaces, not vice versa.
- **`backend/internal/eval`** — probes and the outcome-vector scorer. Owns ADR-007.
- **`backend/internal/api`** — HTTP + WebSocket surface, sessions, auth. The only package with
  transport concerns. Calls into the packages above; they never call back into it.
- **`backend/internal/orgstate`** — business + engineering-org layers: tickets, comms, SLOs,
  traffic curves, backlog. Pure-ish state that the sim engine reads and the api exposes.
- **`frontend/`** — the workspace. Reads real state through the api; never simulates.
- **`scenarios/`** — content. No platform code. Authored against SCENARIO_SPEC + PLUGIN_SDK.

Dependency rule (import direction): `api` → {`scenario`, `eval`, `sim`, `orgstate`} → `infra`.
Nothing imports `api`. `infra` imports nothing from the others. Violations are bugs.

---

## 6. Non-goals (v1)

Not a certification cram tool. Not multiplayer. Not a hosted SaaS. Not a cloud-bill generator
(no real AWS/GCP; cloud *concepts* are modeled, cost is *estimated* and labeled "illustrative").
Not a general IDE. Not a replacement for reading docs — runbooks and docs are content, authored
per scenario.

---

## 7. Guiding principles (tie-breakers for judgment calls)

Real over convenient. Outcome over action. Persistent over resettable. Ambiguity increases with
level, not command difficulty (a Staff task is "reduce incidents 60%, nobody knows why," not "a
longer command"). Every consequence must be traceable to a real state change. If the platform
asserts it, real tooling must confirm it.
