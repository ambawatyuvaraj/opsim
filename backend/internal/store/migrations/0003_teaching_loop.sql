-- 0003 — the teaching loop (post-shift review): captured terminal commands and
-- the user-authored postmortem. Feedback is what turns practice into learning.

-- One row per command the user runs in the jump terminal (input lines only —
-- the useful signal for review, not raw keystroke bytes). sim_time in ns.
CREATE TABLE transcript (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    sim_time   bigint NOT NULL,
    wall_at    timestamptz NOT NULL DEFAULT now(),
    line       text NOT NULL
);
CREATE INDEX transcript_session_idx ON transcript (session_id, wall_at);

-- The user's written postmortem for a session (a core SRE skill: writing it).
CREATE TABLE postmortems (
    session_id  uuid PRIMARY KEY REFERENCES sessions (id) ON DELETE CASCADE,
    summary     text NOT NULL DEFAULT '',
    root_cause  text NOT NULL DEFAULT '',
    remediation text NOT NULL DEFAULT '',
    prevention  text NOT NULL DEFAULT '',
    updated_at  timestamptz NOT NULL DEFAULT now()
);
