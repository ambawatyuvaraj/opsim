# Contributing

Two kinds of contribution: **platform** (Go/React, the engine and UI) and **scenarios** (content).
Most people should start with scenarios — you can add a lot of value without touching platform code.

## Prerequisites
- Docker (with the socket accessible) and Docker Compose.
- ~16 GB RAM free (a scenario runs a Kind cluster + observability; see README).
- Go (backend) and Node (frontend) for platform work; scenario-only authors need neither to run
  the stack, just Docker.
- For `make lint` / `make test-integration` on the host: `golangci-lint` and `kind` in
  `~/go/bin` (`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest`,
  `go install sigs.k8s.io/kind@v0.24.0`) plus `kubectl` and `git`. The Makefile puts
  `~/go/bin` on PATH. The integration tier expects the compose stack up (Postgres is
  published on 127.0.0.1:5433, Gitea on 127.0.0.1:3000).

## Run the stack
```
make dev          # docker compose up: web, api, postgres, redis, gitea, registry
```
Open the web UI (default http://127.0.0.1:8080). Start scenario 001 from the catalog.

## Platform development
- Read the relevant `docs/*` spec before writing code. The specs are the source of
  truth (precedence in `docs/MASTER_SPEC.md`).
- Respect module boundaries and the import direction (MASTER_SPEC §5). `infra` is the only package
  that touches the Docker socket / client-go.
- Every change: keep the reference scenario passing (`001-checkout-crashloop`), add tests
  (TESTING.md — for sim behavior, drive a fake clock and assert real state), and `make lint`/`make
  test` green.
- Commits: one coherent change each, referencing the spec section, e.g.
  `feat(sim): RecurrenceController per SIMULATION_ENGINE.md §5`.

## Authoring a scenario (no platform code needed for the common case)
1. Scaffold: `make scenario NAME=012-ingress-body-limit` (copies the reference scenario shape).
2. Edit `scenario.yaml` (schema: `docs/SCENARIO_SPEC.md §2`). Set metadata, the company ticket,
   the infra to stand up, the incident's symptom + root-cause probes, evaluation weights (must sum
   to 1.0), and progressive hints (coarse → specific, never the answer).
3. Put the **real broken** Kubernetes YAML in `manifests/`. The breakage must be real (a real
   misconfig that really fails), not a description.
4. Seed a **real repo** in `repo/<name>/` — the files the user will inspect/edit. If the intended
   fix is "change the repo and redeploy," make sure the repo actually contains the fixable source.
5. Define probes under `evaluation.probes` using the v1 probe kinds (SCENARIO_SPEC §3). Reference
   only probe IDs you defined.
6. Put the intended fix in `solution/` (author-only, never shown to the user). The acceptance test
   applies it.
7. Add the acceptance test (TESTING.md §4): provision → assert broken → apply `solution/` → assert
   the vector passes. It must pass in CI behind the `integration` tag.
8. For faults that should appear/recur over sim-time (not just a static broken manifest), reference
   a controller in `sim.controllers` (SIMULATION_ENGINE §3.3). If you need a genuinely new
   capability, that's platform work — see PLUGIN_SDK.md and add the controller/injector/probe with
   its own test.

### Scenario quality bar
- Symptom-only ticket (no cause, no steps). Difficulty comes from ambiguity, not command length.
- Starts genuinely broken; real tooling confirms the symptom.
- Scored on outcomes, not commands. Weights match the level (Intern → availability/correctness;
  Staff → reliability_over_time/cost/security).
- Has a real intended fix in `solution/` and a passing acceptance test.

## Deferred areas (don't build early)
AI Mentor model backend, sprawling multi-repo fiction, hosted/multi-tenant mode, marketplace
distribution. Keep the seams (interfaces) clean so they drop in later.

## Code of conduct
Be kind, be precise, prefer real over convenient. Assume good faith. Keep the reference scenario
green — it's how we all trust the platform still works.
