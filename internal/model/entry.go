package model

import (
	"time"

	"github.com/google/uuid"
)

// Entry represents a movie entry in a watch group
type Entry struct {
	ID               uuid.UUID
	MovieID          uuid.UUID
	GroupNumber      int
	Position         int // Position within the group (1 = first)
	AddedAt          time.Time
	PickedByPersonID *uuid.UUID

	// Joined data (populated by repository)
	Movie          *Movie
	Ratings        []*Rating
	PickedByPerson *Person
}

// EntryGroupState tracks mutable group numbering and the historical first group.
type EntryGroupState struct {
	Version            int64
	FirstGroupCapacity int
}

// Capacity follows the historical group rather than a compacted display number.
func (s EntryGroupState) Capacity(group int) int {
	if group == 1 && s.FirstGroupCapacity != 9 {
		return 8
	}
	return 9
}

// CreateEntryInput represents the input for creating an entry
type CreateEntryInput struct {
	MovieID          uuid.UUID
	GroupNumber      int
	GroupVersion     *int64
	PickedByPersonID *uuid.UUID
}

// UpdateEntryInput represents the input for updating an entry
type UpdateEntryInput struct {
	GroupNumber      *int
	GroupVersion     *int64
	PickedByPersonID *uuid.UUID
}

// AverageRating returns the average rating for this entry, or nil if no ratings
func (e *Entry) AverageRating() *float64 {
	if len(e.Ratings) == 0 {
		return nil
	}

	var sum float64
	for _, r := range e.Ratings {
		sum += r.Score
	}
	avg := sum / float64(len(e.Ratings))
	return &avg
}

// RatingCount returns the number of ratings for this entry
func (e *Entry) RatingCount() int {
	return len(e.Ratings)
}

// MissingRaters returns the persons, in the given order, who have not rated
// this entry yet.
func (e *Entry) MissingRaters(persons []*Person) []*Person {
	var missing []*Person
	for _, person := range persons {
		if !e.RatedBy(person.ID) {
			missing = append(missing, person)
		}
	}
	return missing
}

// RatedBy reports whether the person has rated this entry.
func (e *Entry) RatedBy(personID uuid.UUID) bool {
	return e.ScoreBy(personID) != nil
}

// ScoreBy returns the person's score for this entry, or nil if they have not
// rated it.
func (e *Entry) ScoreBy(personID uuid.UUID) *float64 {
	for _, r := range e.Ratings {
		if r.PersonID == personID {
			return &r.Score
		}
	}
	return nil
}
