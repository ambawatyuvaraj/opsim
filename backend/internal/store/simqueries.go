package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Sim-clock persistence (SIMULATION_ENGINE §2.2): Postgres is authoritative;
// the in-memory clock is a cache rebuilt from this row on api start.

type ClockRow struct {
	SimAnchorNS int64
	WallAnchor  time.Time
	Rate        float64
	State       string
	Seed        int64
}

func (s *Store) SaveClock(ctx context.Context, sessionID string, simNowNS int64, rate float64, state string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE sim_clock SET sim_anchor_ns = $2, wall_anchor = now(), rate = $3, state = $4
		WHERE session_id = $1`, sessionID, simNowNS, rate, state)
	return err
}

func (s *Store) LoadClock(ctx context.Context, sessionID string) (ClockRow, error) {
	var r ClockRow
	err := s.Pool.QueryRow(ctx, `
		SELECT sim_anchor_ns, wall_anchor, rate, state, seed FROM sim_clock WHERE session_id = $1`,
		sessionID).Scan(&r.SimAnchorNS, &r.WallAnchor, &r.Rate, &r.State, &r.Seed)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// sim_events: the audit trail of every real mutation (SIMULATION_ENGINE §3.4).

type SimEventRow struct {
	ID         string         `json:"id"`
	SimTime    int64          `json:"sim_time"`
	Controller string         `json:"controller"`
	Kind       string         `json:"kind"`
	Target     string         `json:"target"`
	Detail     map[string]any `json:"detail"`
	CreatedAt  time.Time      `json:"created_at"`
}

func (s *Store) InsertSimEvent(ctx context.Context, sessionID string, simTime int64, controller, kind, target string, detail map[string]any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		raw = []byte(`{}`)
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO sim_events (session_id, sim_time, controller, kind, target, detail)
		VALUES ($1, $2, $3, $4, $5, $6)`, sessionID, simTime, controller, kind, target, raw)
	return err
}

func (s *Store) SimEvents(ctx context.Context, sessionID string) ([]SimEventRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, sim_time, controller, kind, target, COALESCE(detail, '{}'::jsonb), created_at
		FROM sim_events WHERE session_id = $1 ORDER BY sim_time`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SimEventRow{}
	for rows.Next() {
		var r SimEventRow
		var raw []byte
		if err := rows.Scan(&r.ID, &r.SimTime, &r.Controller, &r.Kind, &r.Target, &raw, &r.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Detail)
		out = append(out, r)
	}
	return out, rows.Err()
}
