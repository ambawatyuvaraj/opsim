# BACKEND_SPEC.md — Go services, API, schema

Concrete contracts for the Go backend. Package boundaries and import rules are in MASTER_SPEC
§5; the sim engine internals are in SIMULATION_ENGINE; infra in SYSTEM_ARCHITECTURE §5. This
doc owns the HTTP/WS surface and the Postgres schema.

---

## 1. Package layout

```
backend/
  cmd/api/main.go                 wiring + config + graceful shutdown
  internal/
    api/         http.go ws.go sessions.go auth.go middleware.go   (transport only)
    sim/         clock.go scheduler.go controller.go incident.go
                 consequence.go inject/ (one file per injector)
    infra/       provider.go kind.go docker.go pty.go              (only pkg touching Docker sock)
    scenario/    loader.go validate.go model.go resolve.go
    eval/        probe.go probes/ (http.go prom.go k8s.go loki.go db.go tls.go dns.go) score.go
    orgstate/    tickets.go slo.go traffic.go comms.go
    store/       postgres.go migrations/ queries.go               (DB access; sqlc or pgx)
    events/      redis.go bus.go                                  (pub/sub + scheduler queue)
    config/      config.go
```
Import direction (enforced): `api → {scenario, eval, sim, orgstate} → infra`; `store`/`events`/
`config` are leaf utilities usable by any package; nothing imports `api`.

Suggested libraries: `pgx` (Postgres), `chi` or stdlib `net/http` + a small router, `nhooyr.io/
websocket` or `gorilla/websocket`, `client-go` (k8s), the Docker SDK (`github.com/docker/docker/
client`), `sigs.k8s.io/kind` invoked as library or CLI. Pick and record in this section when you
commit them.

**Decisions (recorded Phase 0):**
- Module path: `opsim.dev/opsim/backend`. Go 1.25.
- Router: stdlib `net/http` `ServeMux` (Go ≥1.22 method patterns) — no router dependency until a
  concrete need appears.
- Postgres: `github.com/jackc/pgx/v5` (pgxpool). Redis: `github.com/redis/go-redis/v9`.
- Migrations: tiny in-house migrator in `store/migrate.go` — embedded `NNNN_name.sql` files,
  forward-only, one tx per file, recorded in `schema_migrations`. No external migration dep.
- Logging: stdlib `log/slog`, JSON handler.
- Lint: `golangci-lint` v2 (config `backend/.golangci.yml`).
- WebSocket lib: `github.com/coder/websocket` (chosen Phase 1 with the terminal work).
- Package additions (Phase 1): `internal/session` — session lifecycle, provisioning,
  continuous evaluator, in-process frame Hub (import direction: api → session →
  {scenario, eval} → infra); `internal/mentor` — the ADR-009 Mentor interface + Static
  implementation. YAML: `gopkg.in/yaml.v3` (strict KnownFields).
- Deviation (recorded final review): the planned `internal/orgstate` package has no
  standalone code in v1 — tickets/SLOs/comms are thin relational state owned by
  `store` and orchestrated by `session` (comms scheduling lives with the sim wiring
  that plants their events). The boundary becomes a real package when org/business
  logic grows behavior of its own (traffic curves already live in `sim.Traffic`).

---

## 2. HTTP API (REST)

All under `/api`. JSON. Auth via session cookie (local single-user default may auto-login;
keep the auth seam per BACKEND auth.go so 2FA/multi-user can slot in later).

```
Auth & user
  POST   /api/auth/login                {user} → sets session cookie
  POST   /api/auth/logout
  GET    /api/me                         → current user + active session summary

Scenarios (content)
  GET    /api/scenarios                  → catalog: id, title, level, roles, summary, est_time
  GET    /api/scenarios/{id}             → full metadata (ticket, business context, SLOs, hints count)

Sessions (a user running a scenario)
  POST   /api/sessions                   {scenario_id} → provisions infra, returns session
  GET    /api/sessions/{id}              → state: infra status, clock, incidents, score-so-far
  POST   /api/sessions/{id}/pause        → pause sim-clock (re-pin anchor)
  POST   /api/sessions/{id}/resume
  POST   /api/sessions/{id}/submit       → run full evaluation, return outcome vector + roll-up
  DELETE /api/sessions/{id}              → tear down category-B infra

World & work surface (within a session)
  GET    /api/sessions/{id}/tickets                → org/business tickets
  GET    /api/sessions/{id}/incidents              → incidents + states (SIMULATION_ENGINE §4)
  GET    /api/sessions/{id}/infra                  → infra diagram model (nodes, edges, health)
  GET    /api/sessions/{id}/clock                  → sim-time, rate, state
  GET    /api/sessions/{id}/hints?incident=…       → next progressive hint (Mentor iface, ADR-009)
  GET    /api/sessions/{id}/score                  → current outcome vector
  GET    /api/sessions/{id}/comms                  → Slack-style messages (Phase 6)

Observability passthrough (read real backends)
  GET    /api/sessions/{id}/metrics?query=…        → proxied PromQL to the real Prometheus
  GET    /api/sessions/{id}/logs?q=…               → proxied LogQL to the real Loki
  (Grafana is embedded/iframed with a scoped, read-only org — FRONTEND_SPEC §5)
```

Errors: RFC-7807-ish `{type, title, status, detail}`. Never leak Docker/socket internals to the
client (SYSTEM_ARCHITECTURE §8); map to platform-level messages.

---

## 3. WebSocket API

**Decision (recorded Phase 0): single multiplexed connection** with typed frames on
`wss://api/sessions/{id}/stream`, as recommended below — one socket per session keeps
backpressure/priority handling (§3.1) in one place.
```
{type:"terminal.attach", target:"jump"}         client→server: request a PTY (see §3.1)
{type:"terminal.data",  data:"..."}             both ways: raw PTY bytes (base64)
{type:"terminal.resize", cols, rows}            client→server
{type:"world.event", event:{...}}               server→client: sim event (incident/metric/consequence)
{type:"eval.update", vector:{...}}              server→client: live outcome-vector deltas
{type:"clock.tick", sim_time, rate, state}      server→client: clock updates (throttled)
```
### 3.1 Terminal specifics
`terminal.attach` opens a real PTY in the session's `jump` container (SYSTEM_ARCHITECTURE §3).
Backpressure: bound the outbound buffer; drop `clock.tick`/metric frames before terminal frames
if saturated (never drop terminal bytes). Terminal is the highest-priority stream.

---

## 4. Postgres schema (initial)

Migrations live in `store/migrations` (numbered, forward-only for v1). Core tables:

```sql
-- identity / session
users(id uuid pk, username text unique, created_at timestamptz);
sessions(id uuid pk, user_id uuid fk, scenario_id text, state text,      -- provisioning|active|paused|ended
         created_at timestamptz, ended_at timestamptz);

-- the sim clock (one row per session) — SIMULATION_ENGINE §2.2
sim_clock(session_id uuid pk fk, sim_anchor_ns bigint, wall_anchor timestamptz,
          rate double precision, state text, seed bigint);

-- incidents — SIMULATION_ENGINE §4.2
incidents(id uuid pk, session_id uuid fk, scenario_incident_key text, state text,
          root_cause_key text, root_cause_addressed boolean default false,
          severity text, triggered_at_sim bigint, detected_at_sim bigint,
          mitigated_at_sim bigint, resolved_at_sim bigint, recurrence_policy jsonb);
incident_symptom_probes(incident_id uuid fk, probe_id text);
incident_rootcause_probes(incident_id uuid fk, probe_id text);

-- consequence graph — SIMULATION_ENGINE §5.1
consequences(id uuid pk, session_id uuid fk, cause_kind text, cause_ref text,
             effect_kind text, effect_ref text, fires_at_sim bigint null,
             fired boolean default false, condition jsonb, created_at_sim bigint);

-- every real mutation a controller makes (audit + postmortem + UI) — SIMULATION_ENGINE §3.4
sim_events(id uuid pk, session_id uuid fk, sim_time bigint, controller text,
           kind text, target text, detail jsonb, created_at timestamptz);

-- evaluation — SIMULATION_ENGINE §7
probe_results(id uuid pk, session_id uuid fk, probe_id text, ok boolean,
              value double precision, detail text, observed_at_sim bigint);
scores(session_id uuid pk fk, vector jsonb, rollup double precision, computed_at_sim bigint);

-- org/business layer — SCENARIO/orgstate
tickets(id uuid pk, session_id uuid fk, key text, title text, body text,
        priority text, status text, assigned bool);
slos(id uuid pk, session_id uuid fk, name text, objective double precision,
     window_sim bigint, budget_remaining double precision);
comms(id uuid pk, session_id uuid fk, sim_time bigint, sender text, channel text, body text);
```
Indexes: `incidents(session_id, state)`, `consequences(session_id, fired, fires_at_sim)`,
`sim_events(session_id, sim_time)`, `probe_results(session_id, probe_id, observed_at_sim)`.

Notes: sim-times are stored as `bigint` nanoseconds since `t0` (never as timestamps — they are
logical). Wall timestamps use `timestamptz`. Keep the two type-distinct in code to avoid mixing.

---

## 5. Config

Env-driven (12-factor), defaults suitable for local. Keys: `POSTGRES_URL`, `REDIS_URL`,
`GITEA_URL` + admin token, `REGISTRY_URL`, `DOCKER_HOST` (socket), `API_ADDR` (default
`127.0.0.1:8080`), `SCENARIOS_DIR` (default `/scenarios`), `KIND_NODE_IMAGE`. All read in
`config/config.go`; no config read outside that package.

---

## 6. Testing hooks (see TESTING.md)

- The clock accepts an injectable wall-clock (`Clock{now func() time.Time}`) so tests advance
  time deterministically.
- `InfraProvider` has a `FakeProvider` for unit tests that need no Docker; integration tests use
  the real Kind provider behind a build tag (`//go:build integration`).
- Probes accept a context with timeout; tests assert probe retry/timeout behavior.
