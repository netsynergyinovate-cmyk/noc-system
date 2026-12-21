package store

import (
	"context"
	"errors"
)

// Batch 11 map infrastructure mutasi 10: create/move/delete
// memakai ulang InfrastructureStore Batch 5 apa adanya (service
// legacy sama; Q2 escape wildcard + Q3 error DB jujur tercatat).
// Parent tidak punya padanan Batch 5: satu update parent_id cocok
// id persis, 0 baris tetap sukses, error DB naik (500 generik
// datar di handler, legacy bocor pesan), nol audit/actor persis
// legacy.
func (s *InfrastructureStore) UpdateInfrastructureParent(
	ctx context.Context, id string, parentID *string) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	if id == "" {
		return errors.New("ID perangkat tidak valid.")
	}
	var arg any
	if parentID != nil {
		arg = *parentID
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE network_infrastructure SET parent_id = $1
		WHERE id = $2`, arg, id)
	return err
}
