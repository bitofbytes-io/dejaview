package repository

import (
	"context"
	"fmt"

	"github.com/drywaters/dejaview/internal/model"
)

// GetTastePairs returns, for each pair of people who have rated at least one
// movie in common, how many movies they share, the mean absolute difference
// between their scores, and the correlation of their scores. Every shared
// rating counts, not only family-rated movies, since a pair needs just their
// own two scores. PersonA sorts before PersonB.
func (r *StatsRepository) GetTastePairs(ctx context.Context) ([]model.TastePair, error) {
	query := `
		SELECT a.person_id, b.person_id, COUNT(*),
			AVG(ABS(a.score - b.score)),
			CORR(a.score::float8, b.score::float8)
		FROM ratings a
		JOIN ratings b ON b.entry_id = a.entry_id AND b.person_id > a.person_id
		GROUP BY a.person_id, b.person_id
		ORDER BY a.person_id, b.person_id`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get taste pairs: %w", err)
	}
	defer rows.Close()

	var pairs []model.TastePair
	for rows.Next() {
		var pair model.TastePair
		if err := rows.Scan(&pair.PersonA, &pair.PersonB, &pair.SharedMovies, &pair.AvgGap, &pair.Correlation); err != nil {
			return nil, fmt.Errorf("scan taste pair: %w", err)
		}
		pairs = append(pairs, pair)
	}

	return pairs, rows.Err()
}

// GetSummaryStats returns the compact family totals displayed at the bottom of the page.
func (r *StatsRepository) GetSummaryStats(ctx context.Context) (totalWatched, totalRuntime, fullyRatedCount int, err error) {
	query := `
		SELECT
			(SELECT COUNT(*) FROM entries),
			(SELECT COALESCE(SUM(m.runtime_minutes), 0)
			 FROM entries e JOIN movies m ON m.id = e.movie_id),
			(SELECT COUNT(*) FROM (
				SELECT entry_id
				FROM ratings
				GROUP BY entry_id
				` + fullyRated + `
			) fully_rated)`

	err = r.pool.QueryRow(ctx, query).Scan(&totalWatched, &totalRuntime, &fullyRatedCount)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("get summary stats: %w", err)
	}
	return totalWatched, totalRuntime, fullyRatedCount, nil
}
