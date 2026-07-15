package store

import (
	"context"
	"time"
)

// Teaching-loop persistence (post-shift review): terminal transcript + the
// user-authored postmortem.

type TranscriptLine struct {
	SimTime int64     `json:"sim_time"`
	WallAt  time.Time `json:"wall_at"`
	Line    string    `json:"line"`
}

func (s *Store) AppendTranscript(ctx context.Context, sessionID string, simTime int64, line string) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO transcript (session_id, sim_time, line) VALUES ($1, $2, $3)`,
		sessionID, simTime, line)
	return err
}

func (s *Store) Transcript(ctx context.Context, sessionID string) ([]TranscriptLine, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT sim_time, wall_at, line FROM transcript WHERE session_id = $1 ORDER BY wall_at`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TranscriptLine{}
	for rows.Next() {
		var t TranscriptLine
		if err := rows.Scan(&t.SimTime, &t.WallAt, &t.Line); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type Postmortem struct {
	Summary     string `json:"summary"`
	RootCause   string `json:"root_cause"`
	Remediation string `json:"remediation"`
	Prevention  string `json:"prevention"`
}

func (s *Store) SavePostmortem(ctx context.Context, sessionID string, p Postmortem) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO postmortems (session_id, summary, root_cause, remediation, prevention, updated_at)
		VALUES ($1,$2,$3,$4,$5, now())
		ON CONFLICT (session_id) DO UPDATE SET
		  summary = $2, root_cause = $3, remediation = $4, prevention = $5, updated_at = now()`,
		sessionID, p.Summary, p.RootCause, p.Remediation, p.Prevention)
	return err
}

func (s *Store) Postmortem(ctx context.Context, sessionID string) (Postmortem, bool, error) {
	var p Postmortem
	err := s.Pool.QueryRow(ctx,
		`SELECT summary, root_cause, remediation, prevention FROM postmortems WHERE session_id = $1`,
		sessionID).Scan(&p.Summary, &p.RootCause, &p.Remediation, &p.Prevention)
	if err != nil {
		return p, false, nil
	}
	return p, true, nil
}
