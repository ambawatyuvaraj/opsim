# TESTING.md — How we test (including how to test a simulation)

Testing this system has one unusual challenge: behavior depends on a logical clock driving real
infrastructure over time. This doc says how to test that without flaky, slow, wall-clock-bound
tests, plus the ordinary layers.

---

## 1. Test layers

- **Unit (fast, no Docker).** Pure logic: the clock/scheduler (with an injected wall-clock), the
  incident state machine, consequence-graph ordering, the scorer, scenario validation, probe
  assertion DSL. Use `FakeProvider` (BACKEND_SPEC §6) so no real infra is needed. These run on
  every commit and must stay fast.
- **Integration (`//go:build integration`, needs Docker).** Real Kind cluster + real InfraProvider.
  Controllers/injectors/probes against real infra. Slower; run in CI and on demand, not on every
  keystroke.
- **Scenario acceptance (integration).** Per scenario: stand it up, apply `solution/`, assert a
  passing outcome vector. This is the canary suite (see §4).
- **Frontend.** Component tests for panels; a small e2e (Playwright) that starts session 001, opens
  the terminal, and asserts the ticket + live vector render. Keep e2e minimal and stable.

---

## 2. Testing a simulation (the important part)

The rule: **never test time-based behavior by sleeping.** Inject the wall-clock and advance it.

### 2.1 Injectable wall-clock
`sim.Clock` is constructed with `now func() time.Time` (BACKEND_SPEC §6). In tests, back it with a
controllable fake:
```go
fake := clocktest.New(t0)              // returns a func() time.Time you control
clk  := sim.NewClock(fake.Now, seed)
// ... advance logical time by moving the fake wall-clock and letting the scheduler tick:
fake.Advance(10 * time.Second)         // with rate=3600, this is ~10 sim-hours
scheduler.TickOnce(ctx, world)         // deterministic single tick (test-only entrypoint)
```
Expose a test-only `TickOnce` so tests drive the loop deterministically instead of racing the
real 1s scheduler interval.

### 2.2 Assert the REAL mutation, not an internal flag
A controller test asserts that the InfraProvider was asked to change real state at the right
sim-time. With `FakeProvider`, record calls and assert:
```go
// CertExpiryController unit test
world.Clock = clockAt(expiresAt - 1)   // just before
scheduler.TickOnce(ctx, world)
require.Empty(t, fake.Provider.ApplyManifestCalls)   // no fault yet
world.Clock = clockAt(expiresAt)       // reach threshold
scheduler.TickOnce(ctx, world)
require.Len(t, fake.Provider.ApplyManifestCalls, 1)  // real secret swap issued
require.Contains(t, fake.Provider.ApplyManifestCalls[0].YAML, "expired")
scheduler.TickOnce(ctx, world)         // idempotency
require.Len(t, fake.Provider.ApplyManifestCalls, 1)  // still 1 — no double-apply
```
The integration version does the same against a real Kind cluster and asserts a real TLS handshake
now fails (e.g. `openssl s_client` / an `https` probe returns a cert error).

### 2.3 Determinism
Seed everything (ADR-010). A test that runs a scenario twice with the same seed must inject the
same faults at the same sim-times. Add a test that asserts two runs produce identical `sim_events`
sequences (modulo wall timestamps).

### 2.4 The clamp (no skipped events)
Test that with a large `rate`, the scheduler still fires an event planted between ticks: set rate
high, place an event at `t0 + 5 sim-min`, advance the fake wall-clock by an amount that would jump
past it, and assert the event fired exactly once at the right sim-time (SIMULATION_ENGINE §2.3).

### 2.5 Recurrence & consequences
- Mitigate-without-resolve: drive probes so symptom passes but root-cause fails; advance past
  `recurrence.delay`; assert the injector re-applied the real fault and the incident is `Recurred`
  (SIMULATION_ENGINE §4.3, §5).
- Cross-restart: persist the world, simulate an api restart (rebuild clock from `sim_clock`, reload
  edges), advance; assert unfired edges fire in order (SYSTEM_ARCH §7).

---

## 3. Evaluation tests
- Probe unit tests: assert OK/Value for crafted inputs and that `ctx` timeout + `retries` are
  honored (a probe against a slow/failing endpoint retries then fails cleanly, never hangs).
- Scorer tests: given a fixed probe-result history, assert the vector and the weighted roll-up
  (including that weights summing ≠ 1.0 is rejected at load, SCENARIO_SPEC §2).
- Lazy-vs-real: the memory-leak fixture (SIMULATION_ENGINE §8) asserts the two paths produce the
  expected vector differences.

---

## 4. Scenario acceptance test (the canary)
Every scenario ships one. Shape:
```
1. Provision the scenario (real Kind cluster, observability, seeded repo, broken manifests).
2. Assert it starts BROKEN: the symptom probes fail (real state is really broken).
3. Apply solution/ (the intended fix) via the same paths a user would (kubectl/repo commit).
4. Advance the sim-clock through any relevant windows (recurrence, etc.).
5. Assert the outcome vector passes the scenario's thresholds and the incident reaches Resolved.
6. Tear down.
```
`001-checkout-crashloop` has the reference implementation. CI runs the whole acceptance suite
behind the `integration` tag. **A broken canary blocks merge.** If a change makes a
scenario unstartable or unscoreable, that change is not done.

---

## 5. CI
- On every push: unit tests + lint (Go `go test ./...` sans integration tag; frontend typecheck +
  component tests).
- On PR / nightly: integration + scenario acceptance suite (needs Docker; Kind in CI).
- Lint: `golangci-lint` for Go, `eslint` + `tsc --noEmit` for frontend. `make lint` runs both.
- Keep unit tests under a few seconds total; push slowness into the integration tier.

---

## 6. What not to do
- No `time.Sleep` to "wait for" sim behavior — advance the fake clock and `TickOnce`.
- No asserting on faked symptoms — always assert the real infra state or the provider call that
  produces it.
- No randomness in grading — evaluation is deterministic given probe results; tolerate real-world
  timing only via probe retries/timeouts, never via `rng` in the scorer.
