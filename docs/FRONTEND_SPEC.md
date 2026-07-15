# FRONTEND_SPEC.md — The workspace

The UI should feel like "VS Code meets Jira meets an on-call console" — a single browser
workspace where the user works a real incident. It **reads real state through the api and never
simulates anything** (MASTER_SPEC §5). Design guidance for look/feel: see
`/mnt/skills/public/frontend-design/SKILL.md` when building components.

---

## 1. Layout

A persistent shell with dockable panels (think IDE):

```
┌───────────────────────────────────────────────────────────────────────────┐
│  Top bar: company name · sim-clock (running/paused, rate) · role · score    │
├───────────┬───────────────────────────────────────────────┬────────────────┤
│  Left      │  Center (tabbed)                              │  Right          │
│  · Tickets │  · Terminal (xterm.js, real PTY)              │  · Incident     │
│  · Files   │  · Editor (repo files from Gitea)             │    detail       │
│  · Infra   │  · Dashboards (Grafana/Prom/Loki)             │  · Hints        │
│    diagram │  · Runbooks / Docs                            │  · Comms        │
├───────────┴───────────────────────────────────────────────┴────────────────┤
│  Bottom: logs stream · evaluation vector (live) · event feed (world.event)  │
└───────────────────────────────────────────────────────────────────────────┘
```
Panels are resizable and can be hidden. The Terminal is always one keystroke away — it is the
primary tool. Nothing in the UI is a substitute for doing the real work in the terminal; the
other panels are for observing real state and reading context.

---

## 2. Stack

- **React + TypeScript (strict).** Vite build. Served by nginx in the `web` container.
- **State:** TanStack Query for server state (polling + invalidation) + a small client store
  (Zustand) for UI/panel state. Avoid a heavy global store; most data is server-owned.
- **Realtime:** one WebSocket to `/api/sessions/{id}/stream` (BACKEND_SPEC §3), multiplexed typed
  frames. A thin `useSessionStream` hook fans frames out to subscribers (terminal, clock, eval,
  event feed).
- **Terminal:** `xterm.js` + fit addon; bytes over the WS terminal frames. Real PTY — treat it as
  a dumb, fast pipe (BACKEND_SPEC §3.1). Terminal frames are highest priority.
- **Editor:** Monaco, loading files from the Gitea repo via the api (or directly from a
  read/write path the api brokers). Saving writes back to the repo (this feeds
  automation-quality scoring — SIMULATION_ENGINE §7.4).
- **Charts:** prefer embedding real Grafana (§5). For bespoke small charts, a light lib is fine.
- **Diagram:** the infra diagram is data-driven from `/api/sessions/{id}/infra` (§4).

Record exact library versions in this section when you commit them; keep the dependency set small.

**Deviations recorded at final review (deliberate, v1):** the bottom dock carries the
outcome vector + event feed; the raw log stream lives in the Telemetry tab's LogQL
explorer rather than a third dock panel (density over duplication). Grafana embedding is
deferred — the in-cluster Grafana deploys and its ClusterIP is real, but proxying its full
UI through the api is post-v1; PromQL/LogQL explorers cover the reading-real-telemetry
loop. One terminal per session in v1 (spec allows multiple tabs). The "leaderboard" from
MASTER_SPEC Phase 4 is the per-session score record (scores table); a cross-shift record
view is post-v1.

**Decisions (recorded Phase 0):** React 19 + TypeScript ~5.8 (strict, `noUncheckedIndexedAccess`),
Vite 6, Vitest 3 + Testing Library (jsdom) for component tests, ESLint 9 flat config +
typescript-eslint, Prettier 3. TanStack Query/Zustand/xterm.js/Monaco arrive with their phases
(1 and 4), not before. Dev server and nginx both proxy `/api` (HTTP+WS) to the api container so
the browser only ever talks to one origin.

---

## 3. Core panels

### Tickets (left)
List from `/api/sessions/{id}/tickets`. A ticket opens as the framing of the work: title,
priority, customer impact, timestamps, "your shift started at…" — deliberately **symptom-only**,
no cause, no steps (MASTER_SPEC §1). Selecting a ticket highlights the related incident on the
right and the affected nodes in the infra diagram.

### Terminal (center)
Real shell in the `jump` container. Full-screen toggle. Multiple terminal tabs allowed (each its
own PTY). This is where `kubectl`, `ssh`, `git`, `terraform`, `helm` are run for real.

### Files / Editor (center)
Tree of the scenario repo (from Gitea). Open, edit, save. A "commit & push" affordance (or do it
in the terminal). Edits that are committed are what the evaluator credits as codified fixes.

### Infra diagram (left/center)
Live topology (§4). Node color = real health from probes/metrics. Clicking a node offers quick
actions that just prefill terminal commands (e.g. "describe pod") — never hidden magic; the user
still runs real commands.

### Dashboards (center)
Embedded Grafana + raw PromQL/LogQL explorers backed by the real Prometheus/Loki (§5). These are
the real observability tools, not screenshots.

### Incident detail / Hints / Comms (right)
- **Incident detail:** state (Dormant→…→Resolved), severity, affected services, timeline built
  from `sim_events` (real mutations, at sim-times).
- **Hints:** progressive, pulled one at a time from `/api/.../hints` (Mentor interface, ADR-009).
  Early phases: deterministic hints from `scenario.yaml`. Never dumps the answer.
- **Comms:** Slack-style messages (Phase 6) from the fictional team, at sim-times.

### Bottom dock
- **Logs stream:** tail of real Loki, filterable.
- **Evaluation vector (live):** the outcome vector (SIMULATION_ENGINE §7.2) updating over
  sim-time — availability, error-budget burn, MTTR-so-far, etc. This teaches the user to think in
  outcomes, not commands.
- **Event feed:** `world.event` frames — "incident triggered," "cert expired," "consequence
  fired" — each linking to the `sim_event` detail.

---

## 4. Infra diagram data model

`GET /api/sessions/{id}/infra` returns:
```ts
type InfraGraph = {
  nodes: Array<{
    id: string; label: string;
    kind: "service"|"deployment"|"pod"|"db"|"cache"|"queue"|"ingress"|"storage"|"external";
    health: "healthy"|"degraded"|"down"|"unknown";   // derived from REAL probes/metrics
    meta?: Record<string, string>;                    // e.g. replicas 2/3, p99 820ms
  }>;
  edges: Array<{ from: string; to: string; label?: string }>;
};
```
Health is computed server-side from real probe results; the UI only renders it. Never infer
health client-side from guesses.

---

## 5. Observability embedding

- **Grafana:** run a Grafana in (or alongside) the scenario cluster, provisioned with a
  read-only, scoped org and pre-built dashboards for the scenario. Embed via iframe with the
  session-scoped URL the api provides. The user sees real panels backed by real Prometheus.
- **Prometheus / Loki explorers:** the api proxies PromQL/LogQL (BACKEND_SPEC §2) so the UI can
  offer a query box without exposing the backends directly to the browser.

---

## 6. Clock UX (ADR-004)

The top bar shows sim-time, whether the clock is running or paused, and the current rate
("fast-forwarding overnight" vs "real-time — incident active"). When the adaptive rate slows
during an active incident, surface it subtly so the user understands why time feels different.
Provide pause/resume (calls the api). Never let the UI drive the clock rate — it's server logic;
the UI reflects it.

---

## 7. What NOT to do

- No client-side simulation, ever. If a panel needs state, it comes from the api.
- No fake terminal / command emulation. The terminal is a real PTY pipe.
- No inventing health, metrics, or logs. Missing data renders as `unknown`, not green.
- Don't block the terminal stream behind other frames (priority: terminal > logs > world/clock).
