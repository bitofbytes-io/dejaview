package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/jackc/pgx/v5"
)

// GetTopRatedMovies returns up to limit family-rated entries ranked by family average.
func (r StatsQueries) GetTopRatedMovies(ctx context.Context, limit int) ([]model.RankedMovie, error) {
	query := `
		WITH ` + entryScores + `
		SELECT ` + posterColumns + `, es.average_rating` + entryJoins + `
		JOIN entry_scores es ON es.entry_id = e.id
		ORDER BY es.average_rating DESC, LOWER(m.title), e.id
		LIMIT $1`

	rows, err := r.db.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("get top rated movies: %w", err)
	}
	defer rows.Close()

	var movies []model.RankedMovie
	for rows.Next() {
		var ranked model.RankedMovie
		entry, err := scanPoster(rows, &ranked.AverageRating)
		if err != nil {
			return nil, err
		}
		ranked.Entry = entry
		movies = append(movies, ranked)
	}

	return movies, rows.Err()
}

// GetMostDivisiveMovie returns the family-rated movie (see fullyRated) whose
// lowest and highest scores are furthest apart, breaking ties by the spread
// of all its scores, then by title. It returns nil while no family-rated
// movie has any disagreement.
func (r StatsQueries) GetMostDivisiveMovie(ctx context.Context) (*model.DivisiveMovie, error) {
	query := `
		WITH entry_spread AS (
			SELECT entry_id, MIN(score) AS low, MAX(score) AS high, STDDEV_POP(score) AS spread
			FROM ratings
			GROUP BY entry_id
			` + fullyRated + `
		)
		SELECT e.id, m.title, es.low, es.high
		FROM entry_spread es
		JOIN entries e ON e.id = es.entry_id
		JOIN movies m ON m.id = e.movie_id
		WHERE es.high > es.low
		ORDER BY es.high - es.low DESC, es.spread DESC, LOWER(m.title), e.id
		LIMIT 1`

	var movie model.DivisiveMovie
	err := r.db.QueryRow(ctx, query).Scan(&movie.EntryID, &movie.Title, &movie.LowScore, &movie.HighScore)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get most divisive movie: %w", err)
	}
	return &movie, nil
}
