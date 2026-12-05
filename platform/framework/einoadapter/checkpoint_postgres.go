package einoadapter

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"
)

const checkpointSchemaVersion = 1
const maxCheckpointBytes = 8 << 20

// PostgresCheckpointStore persists ADK checkpoint bytes for one tenant and Run.
// A 32-byte application-managed key encrypts messages and interrupt state.
type PostgresCheckpointStore struct {
	DB       *sql.DB
	TenantID string
	RunID    string
	Key      []byte
	TTL      time.Duration
}

func (s *PostgresCheckpointStore) validate(id string) error {
	if s == nil || s.DB == nil || s.TenantID == "" || s.RunID == "" || id == "" || len(s.Key) != 32 || s.TTL <= 0 || s.TTL > 10*time.Minute {
		return fmt.Errorf("Eino checkpoint store is not configured")
	}
	return nil
}

func (s *PostgresCheckpointStore) associatedData(id string) []byte {
	return []byte(fmt.Sprintf("ainp:eino-checkpoint:v%d:%s:%s:%s", checkpointSchemaVersion, s.TenantID, s.RunID, id))
}

func (s *PostgresCheckpointStore) Get(ctx context.Context, id string) ([]byte, bool, error) {
	if err := s.validate(id); err != nil {
		return nil, false, err
	}
	var version int
	var payload []byte
	err := s.DB.QueryRowContext(ctx, `SELECT schema_version, payload FROM ai_eino_checkpoints WHERE tenant_id=$1 AND run_id=$2 AND checkpoint_id=$3 AND expires_at>now()`, s.TenantID, s.RunID, id).Scan(&version, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if version != checkpointSchemaVersion {
		return nil, false, fmt.Errorf("unsupported Eino checkpoint version")
	}
	block, err := aes.NewCipher(s.Key)
	if err != nil {
		return nil, false, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, false, err
	}
	if len(payload) <= aead.NonceSize() {
		return nil, false, fmt.Errorf("Eino checkpoint payload is invalid")
	}
	clear, err := aead.Open(nil, payload[:aead.NonceSize()], payload[aead.NonceSize():], s.associatedData(id))
	if err != nil {
		return nil, false, fmt.Errorf("Eino checkpoint authentication failed: %w", err)
	}
	return clear, true, nil
}

func (s *PostgresCheckpointStore) Set(ctx context.Context, id string, data []byte) error {
	if err := s.validate(id); err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxCheckpointBytes {
		return fmt.Errorf("Eino checkpoint size is invalid")
	}
	block, err := aes.NewCipher(s.Key)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	payload := aead.Seal(nonce, nonce, data, s.associatedData(id))
	_, err = s.DB.ExecContext(ctx, `INSERT INTO ai_eino_checkpoints (tenant_id,run_id,checkpoint_id,schema_version,payload,expires_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())
		ON CONFLICT (tenant_id,run_id,checkpoint_id) DO UPDATE SET schema_version=EXCLUDED.schema_version,payload=EXCLUDED.payload,expires_at=EXCLUDED.expires_at,updated_at=now()`,
		s.TenantID, s.RunID, id, checkpointSchemaVersion, payload, time.Now().UTC().Add(s.TTL))
	return err
}

// Delete removes a completed or cancelled Run's checkpoint.
func (s *PostgresCheckpointStore) Delete(ctx context.Context, id string) error {
	if err := s.validate(id); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM ai_eino_checkpoints WHERE tenant_id=$1 AND run_id=$2 AND checkpoint_id=$3`, s.TenantID, s.RunID, id)
	return err
}
