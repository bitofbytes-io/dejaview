package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MovieRepository handles database operations for movies
type MovieRepository struct {
	pool *pgxpool.Pool
}

// NewMovieRepository creates a new MovieRepository
func NewMovieRepository(pool *pgxpool.Pool) *MovieRepository {
	return &MovieRepository{pool: pool}
}

// Create returns the ID of the new movie or the existing one with the same TMDB ID.
func (r *MovieRepository) Create(ctx context.Context, input model.CreateMovieInput) (uuid.UUID, error) {
	const query = `
		INSERT INTO movies (title, release_year, poster_url, synopsis, runtime_minutes, tmdb_id, imdb_id, metadata_json)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (tmdb_id) DO NOTHING
		RETURNING id`

	var id uuid.UUID
	err := r.pool.QueryRow(ctx, query,
		input.Title,
		input.ReleaseYear,
		input.PosterURL,
		input.Synopsis,
		input.RuntimeMinutes,
		input.TMDBId,
		input.IMDBId,
		[]byte(input.MetadataJSON),
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) && input.TMDBId != nil {
		// A separate statement sees the conflicting row even if the insert
		// had to wait for a concurrent transaction to commit.
		existing, found, err := r.LookupIDByTMDBID(ctx, *input.TMDBId)
		if err != nil {
			return uuid.Nil, err
		}
		if !found {
			return uuid.Nil, fmt.Errorf("create movie: tmdb_id %d conflicted but was not found", *input.TMDBId)
		}
		return existing, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("create movie: %w", err)
	}
	return id, nil
}

// LookupIDByTMDBID returns the movie ID and whether it was found.
func (r *MovieRepository) LookupIDByTMDBID(ctx context.Context, tmdbID int) (uuid.UUID, bool, error) {
	var id uuid.UUID
	err := r.pool.QueryRow(ctx, `SELECT id FROM movies WHERE tmdb_id = $1`, tmdbID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("get movie by tmdb id: %w", err)
	}
	return id, true, nil
}
