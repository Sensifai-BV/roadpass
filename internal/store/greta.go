package store

import (
	"context"
	"encoding/json"
	"time"
)

// GretaAssessment is one scenario of one GRETA run: what ROADPASS sent and what
// GRETA answered.
type GretaAssessment struct {
	ID         int64           `json:"id"`
	RunID      string          `json:"runId"`
	Project    string          `json:"project"`
	Scenario   string          `json:"scenario"`
	ScenarioID string          `json:"scenarioId"`
	Figures    json.RawMessage `json:"figures"`
	Overrides  json.RawMessage `json:"overrides"`
	Results    json.RawMessage `json:"results,omitempty"`
	Error      string          `json:"error,omitempty"`
	CreatedBy  string          `json:"createdBy,omitempty"`
	CreatedAt  time.Time       `json:"createdAt"`
}

// AddGretaAssessment stores one scenario's assessment.
func (s *Store) AddGretaAssessment(ctx context.Context, orgID string, a GretaAssessment) error {
	var res any
	if len(a.Results) > 0 {
		res = a.Results
	}
	_, err := s.DB.Exec(ctx, `INSERT INTO greta_assessments(org_id,run_id,project,scenario,scenario_id,figures,overrides,results,error,created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		orgID, a.RunID, a.Project, a.Scenario, a.ScenarioID, a.Figures, a.Overrides, res, a.Error, a.CreatedBy)
	return err
}

// GretaAssessments lists an organisation's assessments, newest first.
func (s *Store) GretaAssessments(ctx context.Context, orgID string, limit int) ([]GretaAssessment, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,run_id,project,scenario,scenario_id,figures,overrides,results,error,created_by,created_at
		FROM greta_assessments WHERE org_id=$1 ORDER BY created_at DESC, id DESC LIMIT $2`, orgID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GretaAssessment{}
	for rows.Next() {
		var a GretaAssessment
		var res []byte
		if err := rows.Scan(&a.ID, &a.RunID, &a.Project, &a.Scenario, &a.ScenarioID, &a.Figures, &a.Overrides, &res, &a.Error, &a.CreatedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.Results = res
		out = append(out, a)
	}
	return out, rows.Err()
}
