package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// GetTopRatedMovies returns up to limit family-rated entries ranked by family average.
func (r *StatsRepository) GetTopRatedMovies(ctx context.Context, limit int) ([]model.RankedMovie, error) {
	query := `
		WITH entry_scores AS (
			SELECT entry_id, AVG(score) AS average_rating
			FROM ratings
			GROUP BY entry_id
			` + fullyRated + `
		)
		SELECT e.id, e.movie_id, e.group_number, e.position, e.added_at, e.picked_by_person_id,
			m.id, m.title, m.release_year, m.poster_url, m.runtime_minutes,
			p.id, p.initial, p.name, p.color,
			es.average_rating
		FROM entry_scores es
		JOIN entries e ON e.id = es.entry_id
		JOIN movies m ON m.id = e.movie_id
		LEFT JOIN persons p ON p.id = e.picked_by_person_id
		ORDER BY es.average_rating DESC, LOWER(m.title), e.id
		LIMIT $1`

	rows, err := r.pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("get top rated movies: %w", err)
	}
	defer rows.Close()

	var movies []model.RankedMovie
	for rows.Next() {
		entry := &model.Entry{}
		movie := &model.Movie{}
		var pickerID *uuid.UUID
		var pickerInitial, pickerName, pickerColor *string
		var ranked model.RankedMovie

		if err := rows.Scan(
			&entry.ID,
			&entry.MovieID,
			&entry.GroupNumber,
			&entry.Position,
			&entry.AddedAt,
			&entry.PickedByPersonID,
			&movie.ID,
			&movie.Title,
			&movie.ReleaseYear,
			&movie.PosterURL,
			&movie.RuntimeMinutes,
			&pickerID,
			&pickerInitial,
			&pickerName,
			&pickerColor,
			&ranked.AverageRating,
		); err != nil {
			return nil, fmt.Errorf("scan top rated movie: %w", err)
		}

		entry.Movie = movie
		if pickerID != nil && pickerInitial != nil && pickerName != nil && pickerColor != nil {
			entry.PickedByPerson = &model.Person{ID: *pickerID, Initial: *pickerInitial, Name: *pickerName, Color: *pickerColor}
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
func (r *StatsRepository) GetMostDivisiveMovie(ctx context.Context) (*model.DivisiveMovie, error) {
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
	err := r.pool.QueryRow(ctx, query).Scan(&movie.EntryID, &movie.Title, &movie.LowScore, &movie.HighScore)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get most divisive movie: %w", err)
	}
	return &movie, nil
}
