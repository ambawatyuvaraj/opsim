# IMPLEMENTATION_PLAN.md — The ordered build

This is the implementation backlog, built in order. Each phase ends with something a human can
run and see. Do not start a phase until the previous phase's acceptance criteria pass. Cross-
references point at the spec section that defines the behavior. The reference scenario
(`scenarios/001-checkout-crashloop`) must pass from Phase 1 onward and never regress.

Legend: ▢ task · ✅ acceptance criterion (must be demonstrable, not described).

---

## Phase 0 — Skeleton that boots
Goal: the platform stack comes up cleanly; no scenarios yet.

▢ `docker-compose.yml` bringing up web, api, postgres, redis, gitea, registry (SYSTEM_ARCH §1).
▢ `api` Go skeleton: config (BACKEND_SPEC §5), `/api/health`, Postgres connect + migrations run,
  Redis connect, structured logging, graceful shutdown.
▢ `web` React/TS skeleton (Vite) served by nginx; shows a placeholder workspace shell.
▢ `store/migrations` with the initial schema (BACKEND_SPEC §4). Migrations run on api start.
▢ `Makefile`: `make dev` (compose up), `make test`, `make lint`, `make migrate`.

✅ `docker compose up` → all six services healthy; `GET /api/health` returns ok; web loads the
   shell; migrations applied (verify tables exist).
✅ `make lint` and `make test` pass (even if tests are minimal).

---

## Phase 1 — One real scenario, real-time only (NO sim-clock yet)
Goal: the first genuinely valuable build — a real broken cluster the user fixes, scored on real
state. This proves layers 1–3 + eval end to end before layer 4.

▢ `infra` package + Kind/Docker `InfraProvider` (SYSTEM_ARCH §5): CreateCluster, ApplyManifest,
  GetResource, Exec, OpenPTY, SeedRepo (Gitea), PushImage (registry), DestroyCluster. Only this
  package touches the Docker socket.
▢ `scenario` loader + validator (SCENARIO_SPEC §2): load `001`, validate schema + probe cross-refs
  + weights sum, resolve into infra spec.
▢ Session lifecycle (BACKEND_SPEC §2): `POST /api/sessions` provisions the Kind cluster, deploys
  observability, seeds the `checkout` repo into Gitea, applies the broken manifests, starts a
  `jump` container with a scoped kubeconfig.
▢ Real terminal: `wss://…/stream` `terminal.attach` → PTY in `jump` (SYSTEM_ARCH §3, BACKEND §3.1);
  xterm.js in the UI (FRONTEND §3).
▢ `eval` probes needed by 001: `http`, `k8s-resource`, `repo-check` (PLUGIN_SDK §4); the outcome-
  vector scorer for the declared weights (SIMULATION_ENGINE §7).
▢ Minimal UI: ticket panel, terminal, infra diagram (from `/api/…/infra`), live eval vector.
▢ `001-checkout-crashloop` content complete (already scaffolded): broken manifests, seeded repo,
  probes, `solution/`, README.

✅ Start session 001 → real Kind cluster exists (`docker ps` shows Kind node); checkout pods are
   really in CrashLoopBackOff (real `kubectl get pods` in the browser terminal agrees).
✅ User applies the documented fix in the terminal → pods reach Ready → eval vector shows
   availability/correctness pass and a passing roll-up.
✅ The scenario acceptance test (TESTING §"Scenario acceptance test") stands it up, applies
   `solution/`, and asserts a passing vector — in CI behind the `integration` tag.

---

## Phase 2 — The sim-clock + first controller ("both, now" becomes real)
Goal: introduce logical time and prove a consequence lands on **real** infra at a later sim-time.

▢ `sim.Clock` (SIMULATION_ENGINE §2): logical sim-time, wall anchor, adaptive `rate` (§2.3),
  pause/resume, persistence to `sim_clock`. Injectable wall-clock for tests (BACKEND §6).
▢ `sim.Scheduler` (§2.4): per-session goroutine, event ordering, the **clamp** so fast rates never
  skip a planted event; enqueue events to Redis.
▢ `Controller` interface + registry (PLUGIN_SDK §2) + `CertExpiryController` (SIMULATION_ENGINE
  §3.3) as the first real bridge.
▢ A new scenario (e.g. `010-cert-expiry`) or an evolution of 001 that plants a cert expiring at a
  sim-time; `TrafficController` optional here or Phase 6.
▢ UI clock (FRONTEND §6): sim-time, running/paused, rate; pause/resume wired to the api.
▢ `world.event` + `clock.tick` WS frames (BACKEND §3) streaming to the event feed.

✅ With the sim-clock fast-forwarding, at the planted sim-time the real TLS secret is really
   swapped and real `curl`/handshake against the service really fails (verify in the terminal);
   the event feed shows the `sim_event`.
✅ The user rotating the cert correctly makes `CertExpiryController.Reconcile` a no-op and TLS
   recovers — verified against real infra.
✅ Unit test: inject a fake wall-clock, advance past the trigger, assert the provider was told to
   swap the real secret and that events ordered correctly with the clamp.

---

## Phase 3 — Incident model + consequence graph + real scoring
Goal: root-cause vs symptom, recurrence, persisted consequences across restarts, outcome vector
that distinguishes lazy vs real fixes.

▢ Incident state machine (SIMULATION_ENGINE §4): states, transitions, symptom vs root-cause probes.
▢ `RecurrenceController` (§3.3) + recurrence policy so `Mitigated`-without-`Resolved` recurs.
▢ Consequence graph persistence (§5.1) + scheduler treating unfired edges as events; resume-across-
  restart (SYSTEM_ARCH §7).
▢ Outcome-vector scorer expanded (§7.2): availability, mttr, error_budget_burn, reliability_over_
  time, automation_quality (repo-check), security_posture (audit findings from edges).
▢ The memory-leak scenario (SIMULATION_ENGINE §8) as the fixture proving lazy-vs-real scoring.

✅ Lazy fix (delete pod) → incident `Mitigated`, recurs at the planted sim-delay (real fault re-
   applied, verified), and scores lower on reliability_over_time + error_budget_burn.
✅ Real fix (raise limit + commit patch) → `Resolved`, no recurrence, strong vector.
✅ Kill and restart `api` mid-session → schedulers resume from persisted sim-time, unfired edges
   fire in order (test simulates the restart).

---

## Phase 4 — The workspace UI
Goal: the full on-call console (FRONTEND_SPEC).

▢ Panels: tickets, files+Monaco editor over the Gitea repo, infra diagram with real health,
  embedded Grafana + PromQL/LogQL explorers (proxied), incident detail timeline from `sim_events`,
  progressive hints (StaticMentor), bottom dock (logs, eval vector, event feed).
▢ Commit & push from the editor feeding automation-quality scoring.
▢ Clock UX polish (adaptive-rate indication).

✅ A user can work 001 and the memory-leak scenario entirely in the UI: read the ticket, see real
   topology health change, query real Prometheus/Loki, edit+commit the repo, take hints, watch the
   live vector — without leaving the browser.

---

## Phase 5 — Scenario SDK hardening + catalog breadth
Goal: make authoring safe and grow content.

▢ Finalize controller/injector/probe registries + validation (PLUGIN_SDK §6); fail-fast loader.
▢ Implement the remaining injectors + probe kinds needed by the catalog (SIMULATION_ENGINE §6,
  SCENARIO_SPEC §3).
▢ Author the Intern + Junior catalog rows, then a representative Mid/Senior/Staff each
  (SCENARIO_SPEC §4), each with an acceptance test.
▢ Scenario authoring docs + `make scenario NAME=…` scaffolder (CONTRIBUTING).

✅ At least ~15 scenarios spanning Intern→Staff, each passing its acceptance test in CI.
✅ A new scenario can be added by copying the template and editing `scenario.yaml` + content only
   (no platform code) for the common case.

---

## Phase 6 — Living-world features
Goal: the world evolves independently and work scales beyond single incidents.

▢ `TrafficController` driving a real load generator from the business traffic curve (SIMULATION_
  ENGINE §3.3; orgstate traffic).
▢ Scheduled chaos injection (chaos-monkey style) gated by sim-time + seed.
▢ Slack-style comms at sim-times (orgstate/comms; FRONTEND comms panel).
▢ Multi-session "project" scenarios that persist + pause between sessions.
▢ Postmortem view built from `sim_events` + incident timeline.

✅ Leaving and returning (wall or sim time) preserves an evolving world: traffic curve advances,
   an unaddressed condition degrades further, comms arrive at the right sim-times.

---

## Phase 7 — Deferred integrations
▢ `ModelMentor` behind the existing `Mentor` interface (ADR-009), still Socratic, no core dependency.
▢ Broader tool packs (Terraform/OpenTofu, Ansible, ArgoCD, Vault, Kafka) as scenario content +
  any needed probes/injectors.
▢ Community scenario distribution (packaging/verification) on top of the stable format.

✅ Core still runs with zero API keys; the mentor and packs are additive.

---

## Working notes
- Build in vertical slices: pick the spec for the piece you're building, implement it, then run
  the reference-scenario test before calling it done.
- If a phase's acceptance criterion can't be met because a spec is underspecified, expand the spec
  and proceed. The docs are living seeds.
