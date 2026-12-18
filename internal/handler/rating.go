package handler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/drywaters/dejaview/internal/metrics"
	"github.com/drywaters/dejaview/internal/middleware"
	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/internal/repository"
	"github.com/drywaters/dejaview/internal/ui/pages"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// RatingHandler handles rating-related requests
type RatingHandler struct {
	metrics    *metrics.Metrics
	ratingRepo ratingRepository
	entryRepo  entryRepository
	personRepo personRepository
}

type ratingRepository interface {
	SaveBatch(ctx context.Context, entryID uuid.UUID, changes []model.RatingChange) error
}

type entryRepository interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Entry, error)
}

type personRepository interface {
	GetAll(ctx context.Context) ([]*model.Person, error)
}

// NewRatingHandler creates a new RatingHandler
func NewRatingHandler(ratingRepo ratingRepository, entryRepo entryRepository, personRepo personRepository, m *metrics.Metrics) *RatingHandler {
	return &RatingHandler{
		metrics:    m,
		ratingRepo: ratingRepo,
		entryRepo:  entryRepo,
		personRepo: personRepo,
	}
}

// SaveRatings handles saving all ratings in one request
func (h *RatingHandler) SaveRatings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	entryIDStr := chi.URLParam(r, "id")
	entryID, err := uuid.Parse(entryIDStr)
	if err != nil {
		http.Error(w, "Invalid entry ID", http.StatusBadRequest)
		return
	}

	if !acceptForm(w, r) {
		return
	}

	changes, validationErr := parseRatingChanges(r.PostForm)
	if validationErr == nil && len(changes) > 0 {
		if !h.saveBatch(w, ctx, entryID, changes) {
			return
		}
	}

	// Read once, after any write. A missing entry still takes precedence
	// over invalid score fields, even when there was no batch to save.
	entry, err := h.entryRepo.GetByID(ctx, entryID)
	if err != nil {
		slog.Error("failed to get entry", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if entry == nil {
		http.Error(w, "Entry not found", http.StatusNotFound)
		return
	}
	if validationErr != nil {
		http.Error(w, validationErr.Error(), http.StatusBadRequest)
		return
	}

	persons, err := h.personRepo.GetAll(ctx)
	if err != nil {
		slog.Error("failed to get persons", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	isAuthenticated := middleware.IsAuthenticated(r.Context())
	slog.Info("ratings saved", "entry_id", entryID, "changes", len(changes))
	w.Header().Set("HX-Trigger", `{"showToast": {"message": "Saved!", "type": "success"}}`)
	if err := pages.RatingsCard(entry, persons, isAuthenticated).Render(ctx, w); err != nil {
		slog.Error("failed to render ratings card", "error", err)
	}
}

func (h *RatingHandler) saveBatch(w http.ResponseWriter, ctx context.Context, entryID uuid.UUID, changes []model.RatingChange) bool {
	scoreCount := 0
	for _, change := range changes {
		if change.Score != nil {
			scoreCount++
		}
	}
	err := h.ratingRepo.SaveBatch(ctx, entryID, changes)
	h.metrics.RatingsSaved(writeResult(err), scoreCount)
	switch {
	case err == nil:
		return true
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return false
	case errors.Is(err, repository.ErrPersonNotFound):
		http.Error(w, "Unknown person ID", http.StatusBadRequest)
	case errors.Is(err, repository.ErrEntryNotFound):
		http.Error(w, "Entry not found", http.StatusNotFound)
	default:
		slog.Error("failed to save ratings", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
	return false
}

// parseRatingChanges validates the entire submission before any rating is written.
func parseRatingChanges(form url.Values) ([]model.RatingChange, error) {
	var changes []model.RatingChange
	seen := make(map[uuid.UUID]bool)
	for key, values := range form {
		if !strings.HasPrefix(key, "rating[") {
			continue
		}
		if !strings.HasSuffix(key, "]") || len(values) != 1 {
			return nil, errors.New("invalid or duplicate rating field")
		}
		personID, err := uuid.Parse(strings.TrimSuffix(strings.TrimPrefix(key, "rating["), "]"))
		if err != nil || personID == uuid.Nil {
			return nil, errors.New("invalid person ID")
		}
		if seen[personID] {
			return nil, errors.New("duplicate rating for person")
		}
		seen[personID] = true
		// Compare with what the form displayed, since another browser may
		// have saved a different score while this page was open.
		original := "original[" + personID.String() + "]"
		change := model.RatingChange{PersonID: personID}
		if value := strings.TrimSpace(values[0]); value != "" {
			score, err := parseScore(value)
			if err != nil {
				return nil, err
			}
			if previous, err := strconv.ParseFloat(form.Get(original), 64); err == nil && previous == score {
				continue
			}
			change.Score = &score
		} else if form.Has(original) && form.Get(original) == "" {
			continue
		}
		changes = append(changes, change)
	}
	// Stable locking order also avoids deadlocks between overlapping submissions.
	slices.SortFunc(changes, func(a, b model.RatingChange) int { return bytes.Compare(a.PersonID[:], b.PersonID[:]) })
	return changes, nil
}

func parseScore(value string) (float64, error) {
	score, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(score) || score < 0 || score > 10 || math.Round(score*10) != score*10 {
		return 0, errors.New("ratings must be from 0 to 10 in tenths")
	}
	return score, nil
}
