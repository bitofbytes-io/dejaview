package repository

import (
	"context"
	"fmt"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RatingRepository handles database operations for ratings
type RatingRepository struct {
	pool *pgxpool.Pool
}

// NewRatingRepository creates a new RatingRepository
func NewRatingRepository(pool *pgxpool.Pool) *RatingRepository {
	return &RatingRepository{pool: pool}
}

// SaveBatch applies a validated submission atomically. Omitted people are
// unchanged. It returns ErrPersonNotFound when a score names an unknown person
// and ErrEntryNotFound when the entry no longer exists. A lost commit response
// returns an error wrapping ErrCommitOutcomeUnknown and the original cause.
func (r *RatingRepository) SaveBatch(ctx context.Context, entryID uuid.UUID, changes []model.RatingChange) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin rating batch: %w", err)
	}
	// Rollback is a no-op after a successful commit.
	defer func() { _ = tx.Rollback(ctx) }()
	// A clear does not exercise either foreign key. Check the entry and
	// raters even for delete-only batches, and keep the entry until commit.
	personIDs := make([]uuid.UUID, len(changes))
	for i, change := range changes {
		personIDs[i] = change.PersonID
	}
	var exists, unknown bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM entries WHERE id = $1 FOR KEY SHARE),
		       EXISTS (SELECT 1 FROM unnest($2::uuid[]) AS c(id)
		               LEFT JOIN persons p ON p.id = c.id WHERE p.id IS NULL)`,
		entryID, personIDs).Scan(&exists, &unknown); err != nil {
		return fmt.Errorf("check rating targets: %w", err)
	}
	if !exists {
		return ErrEntryNotFound
	}
	if unknown {
		return ErrPersonNotFound
	}
	for _, change := range changes {
		if change.Score == nil {
			_, err = tx.Exec(ctx, `DELETE FROM ratings WHERE person_id = $1 AND entry_id = $2`, change.PersonID, entryID)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO ratings (person_id, entry_id, score) VALUES ($1, $2, $3)
    ON CONFLICT (person_id, entry_id) DO UPDATE SET score = EXCLUDED.score`, change.PersonID, entryID, *change.Score)
		}
		if isForeignKeyViolation(err, "ratings_person_id_fkey") {
			return ErrPersonNotFound
		}
		if isForeignKeyViolation(err, "ratings_entry_id_fkey") {
			return ErrEntryNotFound
		}
		if err != nil {
			return fmt.Errorf("save rating batch: %w", err)
		}
	}
	if err := commitWrite(ctx, tx); err != nil {
		return fmt.Errorf("commit rating batch: %w", err)
	}
	return nil
}
