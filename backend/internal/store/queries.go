package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Typed row structs — sim-times are int64 ns since t0 (BACKEND_SPEC §4 note).

type Session struct {
	ID         string
	UserID     string
	ScenarioID string
	State      string // provisioning|active|paused|ended|failed
	CreatedAt  time.Time
}

type TicketRow struct {
	ID          string
	Key         string
	Title       string
	Body        string
	Priority    string
	Status      string
	ProjectKey  string
	ProjectName string
	IssueType   string
	Labels      []string
}

type ProbeResultRow struct {
	ProbeID       string
	OK            bool
	Value         float64
	Detail        string
	ObservedAtSim int64
}

var ErrNotFound = errors.New("store: not found")

// EnsureUser returns the id for username, creating it if needed (local
// single-user auto-login — BACKEND_SPEC §2 auth seam).
func (s *Store) EnsureUser(ctx context.Context, username string) (string, error) {
	var id string
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO users (username) VALUES ($1)
		ON CONFLICT (username) DO UPDATE SET username = EXCLUDED.username
		RETURNING id`, username).Scan(&id)
	return id, err
}

func (s *Store) CreateSession(ctx context.Context, userID, scenarioID string, seed int64) (string, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO sessions (user_id, scenario_id, state) VALUES ($1, $2, 'provisioning')
		RETURNING id`, userID, scenarioID).Scan(&id); err != nil {
		return "", err
	}
	// One clock row per session from birth (SIMULATION_ENGINE §2.2). Phase 1 runs
	// real-time (rate=1, paused semantics unused) but the row exists for Phase 2.
	if _, err := tx.Exec(ctx, `
		INSERT INTO sim_clock (session_id, sim_anchor_ns, wall_anchor, rate, state, seed)
		VALUES ($1, 0, now(), 1.0, 'running', $2)`, id, seed); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

func (s *Store) SetSessionState(ctx context.Context, id, state string) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE sessions SET state = $2, ended_at = CASE WHEN $2 IN ('ended','failed') THEN now() ELSE ended_at END
		WHERE id = $1`, id, state)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	var out Session
	err := s.Pool.QueryRow(ctx, `
		SELECT id, user_id, scenario_id, state, created_at FROM sessions WHERE id = $1`, id).
		Scan(&out.ID, &out.UserID, &out.ScenarioID, &out.State, &out.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

// ActiveSessions lists sessions that were live when the api last ran (used on
// restart to resume or clean up — SYSTEM_ARCH §7).
func (s *Store) ActiveSessions(ctx context.Context) ([]Session, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, user_id, scenario_id, state, created_at FROM sessions
		WHERE state IN ('provisioning','active','paused')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var v Session
		if err := rows.Scan(&v.ID, &v.UserID, &v.ScenarioID, &v.State, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) InsertTicket(ctx context.Context, sessionID string, t TicketRow) error {
	labels, err := json.Marshal(t.Labels)
	if err != nil {
		labels = []byte(`[]`)
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO tickets (session_id, key, title, body, priority, status,
		                     project_key, project_name, issue_type, labels)
		VALUES ($1, $2, $3, $4, $5, 'open', $6, $7, $8, $9)`,
		sessionID, t.Key, t.Title, t.Body, t.Priority,
		t.ProjectKey, t.ProjectName, t.IssueType, labels)
	return err
}

func (s *Store) Tickets(ctx context.Context, sessionID string) ([]TicketRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, key, title, body, priority, status,
		       project_key, project_name, issue_type, labels
		FROM tickets WHERE session_id = $1`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TicketRow{}
	for rows.Next() {
		var t TicketRow
		var labels []byte
		if err := rows.Scan(&t.ID, &t.Key, &t.Title, &t.Body, &t.Priority, &t.Status,
			&t.ProjectKey, &t.ProjectName, &t.IssueType, &labels); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(labels, &t.Labels)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) InsertProbeResult(ctx context.Context, sessionID string, r ProbeResultRow) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO probe_results (session_id, probe_id, ok, value, detail, observed_at_sim)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		sessionID, r.ProbeID, r.OK, r.Value, r.Detail, r.ObservedAtSim)
	return err
}

// ProbeHistory returns all results for a session ordered by observation time.
func (s *Store) ProbeHistory(ctx context.Context, sessionID string) ([]ProbeResultRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT probe_id, ok, COALESCE(value,0), COALESCE(detail,''), observed_at_sim
		FROM probe_results WHERE session_id = $1 ORDER BY observed_at_sim`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProbeResultRow
	for rows.Next() {
		var r ProbeResultRow
		if err := rows.Scan(&r.ProbeID, &r.OK, &r.Value, &r.Detail, &r.ObservedAtSim); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpsertScore(ctx context.Context, sessionID string, vector map[string]float64, rollup float64, atSim int64) error {
	vec, err := json.Marshal(vector)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO scores (session_id, vector, rollup, computed_at_sim) VALUES ($1, $2, $3, $4)
		ON CONFLICT (session_id) DO UPDATE SET vector = $2, rollup = $3, computed_at_sim = $4`,
		sessionID, vec, rollup, atSim)
	return err
}

func (s *Store) Score(ctx context.Context, sessionID string) (map[string]float64, float64, error) {
	var raw []byte
	var rollup float64
	err := s.Pool.QueryRow(ctx,
		`SELECT vector, rollup FROM scores WHERE session_id = $1`, sessionID).Scan(&raw, &rollup)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	var vec map[string]float64
	if err := json.Unmarshal(raw, &vec); err != nil {
		return nil, 0, fmt.Errorf("scores.vector: %w", err)
	}
	return vec, rollup, nil
}

// Comms (Phase 6, orgstate): messages delivered at sim-times. The key column
// reuses `channel`+`sender`+`sim_time` uniqueness loosely; delivery idempotency
// is tracked via the scenario comm index stored in sender-prefixed form.

type CommRow struct {
	ID      string `json:"id"`
	SimTime int64  `json:"sim_time"`
	Sender  string `json:"sender"`
	Channel string `json:"channel"`
	Body    string `json:"body"`
}

// InsertComm records a delivered comm; the scenario index key is embedded in a
// dedicated sim_events row for idempotency across restarts.
func (s *Store) InsertComm(ctx context.Context, sessionID, key string, simTime int64, sender, channel, body string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var already bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM sim_events
		 WHERE session_id=$1 AND controller='comms' AND kind='comm-delivered' AND target=$2)`,
		sessionID, key).Scan(&already); err != nil {
		return err
	}
	if already {
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO comms (session_id, sim_time, sender, channel, body)
		VALUES ($1,$2,$3,$4,$5)`, sessionID, simTime, sender, channel, body); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO sim_events (session_id, sim_time, controller, kind, target, detail)
		VALUES ($1,$2,'comms','comm-delivered',$3,'{}')`, sessionID, simTime, key); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeliveredCommKeys returns which scenario comm indices already landed.
func (s *Store) DeliveredCommKeys(ctx context.Context, sessionID string) (map[string]bool, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT target FROM sim_events
		WHERE session_id=$1 AND controller='comms' AND kind='comm-delivered'`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

func (s *Store) Comms(ctx context.Context, sessionID string) ([]CommRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, sim_time, sender, channel, body FROM comms
		WHERE session_id = $1 ORDER BY sim_time`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CommRow{}
	for rows.Next() {
		var c CommRow
		if err := rows.Scan(&c.ID, &c.SimTime, &c.Sender, &c.Channel, &c.Body); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
