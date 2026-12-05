package einoadapter

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// PostgresPoCCheckpoint demonstrates the ADK CheckPointStore persistence
// contract. It is deliberately scoped to one tenant and one run.
type PostgresPoCCheckpoint struct {
	DB              *sql.DB
	TenantID, RunID string
}

func (s *PostgresPoCCheckpoint) validate() error {
	if s == nil || s.DB == nil || s.TenantID == "" || s.RunID == "" {
		return fmt.Errorf("checkpoint store is not configured")
	}
	return nil
}
func (s *PostgresPoCCheckpoint) Get(ctx context.Context, id string) ([]byte, bool, error) {
	if err := s.validate(); err != nil {
		return nil, false, err
	}
	if id == "" {
		return nil, false, fmt.Errorf("checkpoint ID is required")
	}
	var data []byte
	err := s.DB.QueryRowContext(ctx, `SELECT payload FROM eino_poc_checkpoints WHERE tenant_id=$1 AND run_id=$2 AND checkpoint_id=$3`, s.TenantID, s.RunID, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}
func (s *PostgresPoCCheckpoint) Set(ctx context.Context, id string, data []byte) error {
	if err := s.validate(); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("checkpoint ID is required")
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO eino_poc_checkpoints (tenant_id,run_id,checkpoint_id,payload,updated_at) VALUES ($1,$2,$3,$4,now()) ON CONFLICT (tenant_id,run_id,checkpoint_id) DO UPDATE SET payload=EXCLUDED.payload,updated_at=now()`, s.TenantID, s.RunID, id, data)
	return err
}
