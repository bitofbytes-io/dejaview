package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StatsQueries can read a single chart or share a snapshot across the page.
type StatsQueries struct {
	db interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
		QueryRow(context.Context, string, ...any) pgx.Row
	}
}

type StatsRepository struct {
	StatsQueries
	pool *pgxpool.Pool
}

func NewStatsRepository(pool *pgxpool.Pool) *StatsRepository {
	return &StatsRepository{StatsQueries: StatsQueries{db: pool}, pool: pool}
}

// Snapshot keeps rankings, totals and eligibility consistent during edits.
// The caller must release the read-only transaction after the last query.
func (r *StatsRepository) Snapshot(ctx context.Context) (StatsQueries, func(), error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return StatsQueries{}, nil, err
	}
	return StatsQueries{db: tx}, func() { _ = tx.Rollback(ctx) }, nil
}

// fullyRated is the HAVING clause, over ratings grouped by entry_id, that
// keeps the entries that count toward the Trophy Room: those rated by all
// but one person, and by at least one. It matches
// model.TrophyRatingThreshold. Only use on raw ratings. Each person has
// at most one rating per entry, enforced by UNIQUE(person_id, entry_id).
const fullyRated = `HAVING COUNT(*) >= GREATEST((SELECT COUNT(*) FROM persons) - 1, 1)`

const entryScores = `entry_scores AS (
	SELECT entry_id, AVG(score) AS average_rating
	FROM ratings GROUP BY entry_id
	` + fullyRated + `
)`
