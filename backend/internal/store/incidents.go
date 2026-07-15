package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Incidents (SIMULATION_ENGINE §4.2) and the consequence graph (§5.1).

type IncidentRow struct {
	ID                 string `json:"id"`
	Key                string `json:"key"`
	State              string `json:"state"`
	RootCauseKey       string `json:"root_cause_key"`
	RootCauseAddressed bool   `json:"root_cause_addressed"`
	Severity           string `json:"severity"`
	TriggeredAtSim     *int64 `json:"triggered_at_sim"`
	DetectedAtSim      *int64 `json:"detected_at_sim"`
	MitigatedAtSim     *int64 `json:"mitigated_at_sim"`
	ResolvedAtSim      *int64 `json:"resolved_at_sim"`
	Recurrences        int    `json:"recurrences"`
}

// EnsureIncident creates the incident row in Dormant if it doesn't exist.
func (s *Store) EnsureIncident(ctx context.Context, sessionID, key, severity string, recurrencePolicy map[string]any) (string, error) {
	pol, _ := json.Marshal(recurrencePolicy)
	var id string
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO incidents (session_id, scenario_incident_key, state, severity, recurrence_policy)
		VALUES ($1, $2, 'dormant', $3, $4)
		ON CONFLICT DO NOTHING
		RETURNING id`, sessionID, key, severity, pol).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = s.Pool.QueryRow(ctx, `
			SELECT id FROM incidents WHERE session_id = $1 AND scenario_incident_key = $2`,
			sessionID, key).Scan(&id)
	}
	return id, err
}

// TransitionIncident updates state and stamps the transition's sim-time column.
func (s *Store) TransitionIncident(ctx context.Context, incidentID, state string, atSim int64, rootCauseAddressed bool) error {
	col := map[string]string{
		"triggered": "triggered_at_sim", "detected": "detected_at_sim",
		"mitigated": "mitigated_at_sim", "resolved": "resolved_at_sim",
	}[state]
	q := `UPDATE incidents SET state = $2, root_cause_addressed = $3 WHERE id = $1`
	if col != "" {
		q = `UPDATE incidents SET state = $2, root_cause_addressed = $3, ` + col + ` = $4 WHERE id = $1`
		_, err := s.Pool.Exec(ctx, q, incidentID, state, rootCauseAddressed, atSim)
		return err
	}
	_, err := s.Pool.Exec(ctx, q, incidentID, state, rootCauseAddressed)
	return err
}

func (s *Store) Incidents(ctx context.Context, sessionID string) ([]IncidentRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT i.id, i.scenario_incident_key, i.state, COALESCE(i.root_cause_key,''),
		       i.root_cause_addressed, COALESCE(i.severity,''),
		       i.triggered_at_sim, i.detected_at_sim, i.mitigated_at_sim, i.resolved_at_sim,
		       (SELECT count(*) FROM sim_events e
		         WHERE e.session_id = i.session_id AND e.kind = 'incident-recurred'
		           AND e.target = i.scenario_incident_key)::int
		FROM incidents i WHERE i.session_id = $1 ORDER BY i.scenario_incident_key`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IncidentRow{}
	for rows.Next() {
		var r IncidentRow
		if err := rows.Scan(&r.ID, &r.Key, &r.State, &r.RootCauseKey, &r.RootCauseAddressed,
			&r.Severity, &r.TriggeredAtSim, &r.DetectedAtSim, &r.MitigatedAtSim,
			&r.ResolvedAtSim, &r.Recurrences); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Consequence graph (§5.1).

type ConsequenceRow struct {
	ID         string
	CauseKind  string
	CauseRef   string
	EffectKind string
	EffectRef  string
	FiresAtSim *int64
	Fired      bool
	Condition  map[string]any
}

func (s *Store) InsertConsequence(ctx context.Context, sessionID string, c ConsequenceRow, createdAtSim int64) (string, error) {
	cond, _ := json.Marshal(c.Condition)
	var id string
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO consequences (session_id, cause_kind, cause_ref, effect_kind, effect_ref,
		                          fires_at_sim, condition, created_at_sim)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
		sessionID, c.CauseKind, c.CauseRef, c.EffectKind, c.EffectRef, c.FiresAtSim, cond, createdAtSim).
		Scan(&id)
	return id, err
}

// UnfiredConsequences loads pending edges — the scheduler treats them as
// planted events so the clamp guarantees they aren't skipped (§5.2).
func (s *Store) UnfiredConsequences(ctx context.Context, sessionID string) ([]ConsequenceRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, cause_kind, cause_ref, effect_kind, effect_ref, fires_at_sim, fired,
		       COALESCE(condition,'{}'::jsonb)
		FROM consequences WHERE session_id = $1 AND fired = false ORDER BY fires_at_sim NULLS LAST`,
		sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ConsequenceRow
	for rows.Next() {
		var r ConsequenceRow
		var raw []byte
		if err := rows.Scan(&r.ID, &r.CauseKind, &r.CauseRef, &r.EffectKind, &r.EffectRef,
			&r.FiresAtSim, &r.Fired, &raw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Condition)
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkConsequenceFired is idempotent: returns true only for the caller that
// actually flipped it (guards double-firing across restarts).
func (s *Store) MarkConsequenceFired(ctx context.Context, id string) (bool, error) {
	tag, err := s.Pool.Exec(ctx,
		`UPDATE consequences SET fired = true WHERE id = $1 AND fired = false`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// FiredAuditFindings counts fired audit_finding edges (security_posture, §7.2).
func (s *Store) FiredAuditFindings(ctx context.Context, sessionID string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM consequences
		WHERE session_id = $1 AND fired = true AND effect_kind = 'audit_finding'`, sessionID).Scan(&n)
	return n, err
}

var _ = time.Time{}
