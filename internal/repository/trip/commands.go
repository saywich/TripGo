package trip

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/saywich/tripgo/internal/infra/postgres/transaction"
)

func (r *Repository) CommandProcessed(ctx context.Context, id uuid.UUID) (bool, error) {
	db := transaction.Executor(ctx, r.pool)
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	if _, err := db.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", id.String()); err != nil {
		return false, fmt.Errorf("lock command: %w", err)
	}

	var exists bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM processed_commands WHERE command_id = $1)", id).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check processed command: %w", err)
	}

	return exists, nil
}

func (r *Repository) SaveProcessedCommand(ctx context.Context, commandID, tripID uuid.UUID) error {
	db := transaction.Executor(ctx, r.pool)
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	_, err := db.Exec(ctx, "INSERT INTO processed_commands (command_id, trip_id) VALUES ($1, $2)", commandID, tripID)
	if err != nil {
		return fmt.Errorf("save processed command: %w", err)
	}

	return nil
}
