# SYSTEM_ARCHITECTURE.md — Processes, topology, wiring

How the four layers (MASTER_SPEC §2) become running containers on one Docker host, and how
the platform reaches into per-scenario infrastructure. Read MASTER_SPEC ADR-002/003/006 first.

---

## 1. Deployment topology (local, single Docker host)

Everything is one `docker compose up`. Two categories of containers:

**A. Platform services (always up, defined in `docker-compose.yml`):**
```
web           React/TS workspace (built with Vite; served by nginx). Talks to api over HTTP+WS.
api           Go binary: HTTP+WS, sessions, auth, sim engine, scenario loader, evaluator.
postgres      Platform + world state (users, sessions, sim_clock, incidents, consequences, scores).
redis         Scheduler event queue + pub/sub for websocket fanout.
gitea         Real Git server; hosts scenario repos the user clones/pushes.
registry      Local OCI registry; hosts scenario images (incl. deliberately-bad tags).
```

**B. Per-scenario infrastructure (created on demand by `api` via the Docker socket):**
```
kind cluster  One or more Kind clusters (K8s nodes = Docker containers on the same daemon).
              The scenario's real app + real Prometheus/Grafana/Loki are deployed INTO it.
jump          A jump/bastion container holding kubeconfig + ssh keys scoped to THIS scenario.
              The browser terminal attaches to a real PTY here.
loadgen       (when a scenario uses TrafficController) a real k6/vegeta container.
```
Category B is ephemeral: created when a session starts a scenario, torn down when it ends
(or persisted+paused if the scenario is a multi-session "project" — MASTER_SPEC Phase 6).

```
        ┌─────────────────────────── Docker host ───────────────────────────┐
        │  ┌──────┐   ┌──────┐   ┌──────────┐   ┌───────┐  ┌────────────┐    │
        │  │ web  │──▶│ api  │──▶│ postgres │   │ redis │  │  gitea     │    │
        │  └──────┘   │      │   └──────────┘   └───────┘  │  registry  │    │
        │             │      │        ▲   uses Docker sock ─┘            │    │
        │             │      │────────┼──────────────┐                  │    │
        │             └──────┘        │              ▼                  │    │
        │        WS PTY  │            │      ┌──────────────── Kind cluster ──┐│
        │  browser ──────┘            │      │ checkout  prometheus  grafana ││
        │                             └────▶ │ jump(PTY) loki        loadgen ││
        │                                    └───────────────────────────────┘│
        └────────────────────────────────────────────────────────────────────┘
```

---

## 2. Process model inside `api`

Single Go process, several goroutine groups:
- **HTTP/WS server** — REST for CRUD + control; WebSocket for (a) terminal PTY streams,
  (b) live world events ("incident triggered," "metric changed"), (c) evaluation updates.
- **Session manager** — one logical session per user-scenario run; owns lifecycle of category-B
  infra for that session.
- **Sim scheduler** — one `sim.Scheduler` goroutine per active session (SIMULATION_ENGINE §2.4),
  reading/writing the clock and enqueuing events to Redis.
- **Controller runners** — consume sim events from Redis and run controllers (idempotent) against
  real infra. Kept separate from the scheduler so long real operations don't block time.
- **Evaluator** — probe execution + outcome-vector roll-up (SIMULATION_ENGINE §7), triggered per
  tick and on submit.

Concurrency budget: local, single user, but a session may run several Kind nodes + observability;
assume a 16 GB machine and keep per-session infra lean (one small cluster unless the scenario
truly needs more). Document machine requirements in README.

---

## 3. How the browser gets a real terminal (ADR-006)

1. UI opens `wss://api/session/{id}/terminal`.
2. `api` execs a real PTY in that session's `jump` container (via the Docker socket / exec API).
3. Bytes are piped bidirectionally over the WebSocket to an xterm.js terminal in the browser.
4. The `jump` container has the real `kubectl`, `ssh`, `git`, `terraform`, `helm` binaries and a
   kubeconfig scoped to this session's Kind cluster only. Commands are real; output is real.

No command emulation anywhere. The terminal is a thin transport over a real shell.

---

## 4. Data flow for "start a scenario"

```
UI: start scenario 001
  → api: create session row, seed sim_clock (seed, t0, rate)
  → scenario loader: read scenarios/001.../scenario.yaml, validate (SCENARIO_SPEC)
  → infra provider: create Kind cluster, deploy observability, seed repo into Gitea,
                    push scenario images to registry, apply (broken) manifests,
                    start jump container with scoped kubeconfig
  → sim engine: instantiate declared controllers with params; scheduler begins ticking
  → eval: register declared probes
  → UI: ticket + infra diagram + terminal + dashboards go live; the problem is REAL
```

---

## 5. The `InfraProvider` abstraction (keeps hosted mode possible — ADR-003)

Domain logic (sim, scenario, eval) must not know it's talking to local Kind. It goes through:

```go
// backend/internal/infra/provider.go
type InfraProvider interface {
    CreateCluster(ctx, ClusterSpec) (ClusterRef, error)
    DestroyCluster(ctx, ClusterRef) error
    ApplyManifest(ctx, ClusterRef, yaml []byte) error
    DeleteResource(ctx, ClusterRef, ResourceRef) error
    GetResource(ctx, ClusterRef, ResourceRef) (Resource, error)
    Exec(ctx, Target, cmd []string) (ExecResult, error)          // into pod or container
    OpenPTY(ctx, Target) (PTY, error)                            // real terminal
    RunJob(ctx, ClusterRef, JobSpec) (JobRef, error)             // e.g. fill-disk job
    WriteFile(ctx, Target, path string, data []byte) error
    SetCgroup(ctx, Target, CgroupSpec) error                     // cpu/mem limits
    NetShape(ctx, Target, NetSpec) error                         // tc netem / iptables
    SeedRepo(ctx, RepoSpec) (RepoRef, error)                     // into Gitea
    PushImage(ctx, ImageSpec) (ImageRef, error)                  // into registry
}
```

Only `backend/internal/infra` implements this (the Kind/Docker impl). Everything else depends on
the interface. A future `HostedProvider` (real cloud, per-user envs) can satisfy the same
interface without touching sim/scenario/eval — that's the entire point of the seam.

**Phase-1 additions (recorded):** the interface also carries `CreateJump(ctx, ClusterRef,
sessionID)` / `RemoveContainer(ctx, name)` (the jump box is category-B infra owned by the
provider) and `CloneURLWithAuth(repo)` (platform-side authenticated clone URL for the
repo-check probe; never exposed to the user surface).

**Reachability (Kind impl):** in-container (compose deployment) the provider uses the
cluster-INTERNAL kubeconfig (`https://<name>-control-plane:6443`) and attaches the api
container to the `kind` docker network; on the host (integration tests) it uses the
host-published endpoint. The jump container always gets the internal kubeconfig — it lives
on the `kind` network. The jump box also joins the platform network so `git` reaches Gitea.

**Observability deploy order:** the minimal real Prometheus/Grafana/Loki/promtail stack
(embedded in `backend/internal/session/addons/`) is applied best-effort and async AFTER the
scenario manifests: a slow image pull must never delay the incident going live. The
platform probe pod (`opsim-system/opsim-probe`) IS required and applied synchronously.

**Deferred provider surface:** `SetCgroup`, `NetShape`, `WriteFile` return ErrNotImplemented
until Phase 2 (fault injectors); `PushImage` until Phase 5 (first scenario shipping images).

---

## 6. Storage & state ownership

- **Postgres** owns durable world state: users, sessions, `sim_clock`, `incidents`,
  `consequences`, `sim_events`, `scores`, org/business state (tickets, SLOs, traffic curves).
  Schema: BACKEND_SPEC §4.
- **Gitea** owns scenario repos (real Git history the user interacts with).
- **Registry** owns scenario images.
- **Kind cluster etcd** owns live K8s state — but it is *derived*, not a source of truth for the
  platform; on teardown it's discarded. The platform reconstructs infra from `scenario.yaml` +
  the consequence graph, not from cluster backups.
- **Redis** owns only transient queue/pubsub; it is safe to flush (the scheduler rebuilds from
  Postgres). Never store durable truth in Redis.

---

## 7. Failure & restart behavior

If `api` restarts: rebuild each active session's in-memory clock from `sim_clock` (re-pin
`wallAnchor=now`, keep `simAnchor`), reload unfired consequence edges, resume schedulers. Kind
clusters survive an api restart (they're independent Docker containers); the provider re-attaches
by cluster name. **Phase-1 interim (recorded):** until the Phase-3 resume work lands, the api
REAPS orphaned sessions on startup — tears down their cluster + jump and marks them `ended` —
rather than pretend to manage a session it lost. Honest teardown over silent drift. If the Docker host reboots, clusters are gone; sessions detect missing clusters
on resume and offer re-provision from `scenario.yaml` + replay of fired consequences up to the
persisted sim-time (deterministic via seed — ADR-010).

---

## 8. Security posture (local)

Single-user local tool. The Docker socket is root-equivalent and is used deliberately (ADR-002).
Rules: the api binds to localhost by default; the socket is never proxied to a network; scenario
"secrets" are synthetic and confined to ephemeral scenario infra; no real cloud credentials ever
enter the system. Any future network exposure is out of scope and must not be enabled without a
dedicated security design (hosted mode).
