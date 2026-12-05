package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/dockpulse/dockpulse/internal/domain"
)

func (s *Store) CreateBatch(ctx context.Context, b domain.Batch) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO update_batches(id,request_id,status,data,created_at) VALUES(?,?,?,?,?)`, b.ID, b.RequestID, b.Status, string(data), ts(b.CreatedAt))
	return err
}
func (s *Store) SaveBatch(ctx context.Context, b domain.Batch) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE update_batches SET status=?,data=? WHERE id=?`, b.Status, string(data), b.ID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return fmt.Errorf("batch missing")
	}
	return err
}
func scanBatch(row interface{ Scan(...any) error }) (domain.Batch, error) {
	var b domain.Batch
	var data string
	var stop bool
	if err := row.Scan(&data, &stop); err != nil {
		return b, err
	}
	if err := json.Unmarshal([]byte(data), &b); err != nil {
		return b, err
	}
	b.StopRequested = stop
	return b, nil
}
func (s *Store) Batch(ctx context.Context, id string) (domain.Batch, error) {
	return scanBatch(s.db.QueryRowContext(ctx, `SELECT data,stop_requested FROM update_batches WHERE id=?`, id))
}
func (s *Store) BatchByRequest(ctx context.Context, id string) (domain.Batch, error) {
	return scanBatch(s.db.QueryRowContext(ctx, `SELECT data,stop_requested FROM update_batches WHERE request_id=?`, id))
}
func (s *Store) ActiveBatch(ctx context.Context) (domain.Batch, error) {
	return scanBatch(s.db.QueryRowContext(ctx, `SELECT data,stop_requested FROM update_batches WHERE status='running'`))
}
func (s *Store) Batches(ctx context.Context) ([]domain.Batch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data,stop_requested FROM update_batches ORDER BY created_at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Batch{}
	for rows.Next() {
		b, e := scanBatch(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
func (s *Store) StopBatch(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE update_batches SET stop_requested=1 WHERE id=? AND status='running'`, id)
	return err
}

func (s *Store) AgentHasActiveMutation(ctx context.Context, agentID string) (bool, error) {
	var active bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM update_jobs WHERE agent_id=? AND action IN ('update','self-update') AND status IN ('queued','running'))`, agentID).Scan(&active)
	return active, err
}
