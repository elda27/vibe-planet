package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type SystemSetting struct {
	Key           string
	ValueJSON     json.RawMessage
	EncryptedBlob []byte
	UpdatedBy     string
	UpdatedAt     time.Time
}

func (s *Store) GetSystemSetting(ctx context.Context, key string) (SystemSetting, error) {
	var rec SystemSetting
	err := s.pool.QueryRow(ctx, `
		SELECT key, value_json, encrypted_blob, updated_by, updated_at
		FROM system_settings WHERE key = $1
	`, key).Scan(&rec.Key, &rec.ValueJSON, &rec.EncryptedBlob, &rec.UpdatedBy, &rec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SystemSetting{}, ErrNotFound
	}
	return rec, err
}

func (s *Store) PutSystemSetting(ctx context.Context, key string, valueJSON json.RawMessage, encryptedBlob []byte, updatedBy string) error {
	if len(valueJSON) == 0 {
		valueJSON = json.RawMessage(`{}`)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO system_settings (key, value_json, encrypted_blob, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (key) DO UPDATE
		SET value_json = EXCLUDED.value_json,
		    encrypted_blob = EXCLUDED.encrypted_blob,
		    updated_by = EXCLUDED.updated_by,
		    updated_at = NOW()
	`, key, valueJSON, encryptedBlob, updatedBy)
	return err
}

func (s *Store) DeleteSystemSetting(ctx context.Context, key string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM system_settings WHERE key = $1`, key)
	return err
}
