package model

import (
	"time"

	"github.com/google/uuid"
)

// Rating represents a family member's rating for a movie entry
type Rating struct {
	ID        uuid.UUID
	PersonID  uuid.UUID
	EntryID   uuid.UUID
	Score     float64 // 0.0 - 10.0
	CreatedAt time.Time
	UpdatedAt time.Time

	// Joined data (populated by repository)
	Person *Person
}

// ScoreColorClass returns the CSS class for a given score value
func ScoreColorClass(score float64) string {
	if score < 4.0 {
		return "rating-low"
	}
	if score < 7.0 {
		return "rating-mid"
	}
	return "rating-high"
}

// RatingChange updates one person's rating; a nil Score deletes it.
type RatingChange struct {
	PersonID uuid.UUID
	Score    *float64
}
