package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Movie represents a movie in the library
type Movie struct {
	ID             uuid.UUID
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Title          string
	ReleaseYear    *int
	PosterURL      *string
	Synopsis       *string
	RuntimeMinutes *int
	TMDBId         *int
	IMDBId         *string
	MetadataJSON   json.RawMessage
}

// CreateMovieInput represents the input for creating a movie
type CreateMovieInput struct {
	Title          string
	ReleaseYear    *int
	PosterURL      *string
	Synopsis       *string
	RuntimeMinutes *int
	TMDBId         *int
	IMDBId         *string
	MetadataJSON   json.RawMessage
}

// FormattedRuntime returns a human-readable runtime string
func (m *Movie) FormattedRuntime() string {
	if m.RuntimeMinutes == nil {
		return ""
	}
	return FormatRuntime(*m.RuntimeMinutes)
}
