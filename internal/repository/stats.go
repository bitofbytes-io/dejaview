package repository

import "github.com/jackc/pgx/v5/pgxpool"

// StatsRepository handles database operations for the Trophy Room.
type StatsRepository struct {
	pool *pgxpool.Pool
}

// NewStatsRepository creates a new StatsRepository.
func NewStatsRepository(pool *pgxpool.Pool) *StatsRepository {
	return &StatsRepository{pool: pool}
}

// fullyRated is the HAVING clause, over ratings grouped by entry_id, that
// keeps the entries that count toward the Trophy Room: those rated by all
// but one person, and by at least one. It matches
// model.TrophyRatingThreshold.
const fullyRated = `HAVING COUNT(DISTINCT person_id) >= GREATEST((SELECT COUNT(*) FROM persons) - 1, 1)`
