-- 0001_initial — the initial schema per BACKEND_SPEC §4.
-- Sim-times are bigint nanoseconds since scenario t0 (logical, never timestamps).
-- Wall timestamps are timestamptz. Keep the two type-distinct in code.

-- identity / session
CREATE TABLE users (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    username   text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES users (id),
    scenario_id text NOT NULL,
    state       text NOT NULL DEFAULT 'provisioning', -- provisioning|active|paused|ended
    created_at  timestamptz NOT NULL DEFAULT now(),
    ended_at    timestamptz
);

-- the sim clock (one row per session) — SIMULATION_ENGINE §2.2
CREATE TABLE sim_clock (
    session_id    uuid PRIMARY KEY REFERENCES sessions (id) ON DELETE CASCADE,
    sim_anchor_ns bigint NOT NULL DEFAULT 0,
    wall_anchor   timestamptz NOT NULL DEFAULT now(),
    rate          double precision NOT NULL DEFAULT 1.0,
    state         text NOT NULL DEFAULT 'paused', -- running|paused
    seed          bigint NOT NULL
);

-- incidents — SIMULATION_ENGINE §4.2
CREATE TABLE incidents (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id            uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    scenario_incident_key text NOT NULL,
    state                 text NOT NULL DEFAULT 'dormant',
    root_cause_key        text,
    root_cause_addressed  boolean NOT NULL DEFAULT false,
    severity              text,
    triggered_at_sim      bigint,
    detected_at_sim       bigint,
    mitigated_at_sim      bigint,
    resolved_at_sim       bigint,
    recurrence_policy     jsonb
);
CREATE INDEX incidents_session_state_idx ON incidents (session_id, state);

CREATE TABLE incident_symptom_probes (
    incident_id uuid NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    probe_id    text NOT NULL,
    PRIMARY KEY (incident_id, probe_id)
);

CREATE TABLE incident_rootcause_probes (
    incident_id uuid NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    probe_id    text NOT NULL,
    PRIMARY KEY (incident_id, probe_id)
);

-- consequence graph — SIMULATION_ENGINE §5.1
CREATE TABLE consequences (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id     uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    cause_kind     text NOT NULL, -- user_action|inaction|prior_incident|config_state
    cause_ref      text NOT NULL,
    effect_kind    text NOT NULL, -- trigger_fault|degrade_service|data_loss|audit_finding|slo_breach
    effect_ref     text NOT NULL,
    fires_at_sim   bigint,        -- null = condition-driven, evaluated each tick
    fired          boolean NOT NULL DEFAULT false,
    condition      jsonb,
    created_at_sim bigint NOT NULL DEFAULT 0
);
CREATE INDEX consequences_pending_idx ON consequences (session_id, fired, fires_at_sim);

-- every real mutation a controller makes (audit + postmortem + UI) — SIMULATION_ENGINE §3.4
CREATE TABLE sim_events (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    sim_time   bigint NOT NULL,
    controller text NOT NULL,
    kind       text NOT NULL,
    target     text NOT NULL,
    detail     jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sim_events_session_time_idx ON sim_events (session_id, sim_time);

-- evaluation — SIMULATION_ENGINE §7
CREATE TABLE probe_results (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id      uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    probe_id        text NOT NULL,
    ok              boolean NOT NULL,
    value           double precision,
    detail          text,
    observed_at_sim bigint NOT NULL
);
CREATE INDEX probe_results_lookup_idx ON probe_results (session_id, probe_id, observed_at_sim);

CREATE TABLE scores (
    session_id      uuid PRIMARY KEY REFERENCES sessions (id) ON DELETE CASCADE,
    vector          jsonb NOT NULL,
    rollup          double precision NOT NULL,
    computed_at_sim bigint NOT NULL
);

-- org/business layer — SCENARIO_SPEC / orgstate
CREATE TABLE tickets (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    key        text NOT NULL,
    title      text NOT NULL,
    body       text NOT NULL DEFAULT '',
    priority   text,
    status     text NOT NULL DEFAULT 'open',
    assigned   boolean NOT NULL DEFAULT true
);

CREATE TABLE slos (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id       uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    name             text NOT NULL,
    objective        double precision NOT NULL,
    window_sim       bigint NOT NULL,
    budget_remaining double precision NOT NULL
);

CREATE TABLE comms (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    sim_time   bigint NOT NULL,
    sender     text NOT NULL,
    channel    text NOT NULL,
    body       text NOT NULL
);
