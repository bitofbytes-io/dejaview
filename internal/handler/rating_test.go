package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/drywaters/dejaview/internal/metrics"
	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/internal/repository"
	"github.com/drywaters/dejaview/test-support/metrictest"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type ratingBatch struct {
	entryID uuid.UUID
	changes []model.RatingChange
}

type stubRatingRepo struct {
	beforeSave func()
	batches    []ratingBatch
	err        error
}

func (s *stubRatingRepo) SaveBatch(_ context.Context, entryID uuid.UUID, changes []model.RatingChange) error {
	if s.beforeSave != nil {
		s.beforeSave()
	}
	s.batches = append(s.batches, ratingBatch{entryID, changes})
	return s.err
}

type stubEntryRepo struct {
	entries []*model.Entry
	err     error
}

func (s *stubEntryRepo) GetByID(context.Context, uuid.UUID) (*model.Entry, error) {
	if len(s.entries) == 0 {
		return nil, s.err
	}
	entry := s.entries[0]
	s.entries = s.entries[1:]
	return entry, nil
}

type stubPersonRepo struct {
	persons []*model.Person
}

func (s *stubPersonRepo) GetAll(context.Context) ([]*model.Person, error) {
	return s.persons, nil
}

func putRatings(h *RatingHandler, id, body string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Put("/api/entries/{id}/ratings", h.SaveRatings)
	req := httptest.NewRequest(http.MethodPut, "/api/entries/"+id+"/ratings", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestSaveRatings(t *testing.T) {
	entryID := uuid.New()
	id := entryID.String()
	deleted, added, updated := uuid.UUID{1}, uuid.UUID{2}, uuid.UUID{3}
	unchanged, unrated := uuid.UUID{4}, uuid.UUID{5}
	persons := []*model.Person{{ID: updated, Name: "Ana"}, {ID: unchanged, Name: "Ben"}}
	entryWithScore := func(score float64) *model.Entry {
		return &model.Entry{ID: entryID, Ratings: []*model.Rating{
			{PersonID: updated, Score: score},
			{PersonID: unchanged, Score: 6},
		}}
	}
	form := url.Values{}
	setRating := func(person uuid.UUID, original, value string) {
		form.Set("original["+person.String()+"]", original)
		form.Set("rating["+person.String()+"]", value)
	}
	setRating(unchanged, "6.0", "6")
	setRating(unrated, "", "")
	untouched := form.Encode()

	setRating(deleted, "7.0", "")
	setRating(added, "", "8.5")
	setRating(updated, "5.0", "7.5")
	edits := []model.RatingChange{
		{PersonID: deleted},
		{PersonID: added, Score: new(8.5)},
		{PersonID: updated, Score: new(7.5)},
	}
	for _, tc := range []struct {
		name, id, body string
		entries        []*model.Entry
		status         int
		want           []ratingBatch
		wantScore      string
	}{
		{"invalid entry ID", "not-a-uuid", form.Encode(), nil, http.StatusBadRequest, nil, ""},
		{"missing entry", id, untouched, nil, http.StatusNotFound, nil, ""},
		{"missing with invalid score", id, "rating[invalid]=11", nil, http.StatusNotFound, nil, ""},
		{"missing after write", id, form.Encode(), nil, http.StatusNotFound, []ratingBatch{{entryID, edits}}, ""},
		{"untouched ratings", id, untouched, []*model.Entry{entryWithScore(5)}, http.StatusOK, nil, "5.0"},
		{"only edited ratings", id, form.Encode(), []*model.Entry{entryWithScore(9.5)}, http.StatusOK, []ratingBatch{{entryID, edits}}, "9.5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ratings := &stubRatingRepo{}
			h := &RatingHandler{ratingRepo: ratings, entryRepo: &stubEntryRepo{entries: tc.entries}, personRepo: &stubPersonRepo{persons: persons}}
			rec := putRatings(h, tc.id, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			if !reflect.DeepEqual(ratings.batches, tc.want) {
				t.Errorf("submitted batches %v, want %v", ratings.batches, tc.want)
			}
			if tc.status == http.StatusOK {
				body := strings.TrimSpace(rec.Body.String())
				// The outerHTML replacement must retain the target ID.
				if !strings.HasPrefix(body, `<div class="card" id="ratings-section">`) {
					t.Fatalf("expected ratings card fragment root, got %q", body)
				}
				if !strings.Contains(body, ">"+tc.wantScore+"</span>") {
					t.Errorf("expected refetched score %s in ratings card, got %q", tc.wantScore, body)
				}
			}
		})
	}
}

func TestSaveRatings_InvalidBatchDoesNotWrite(t *testing.T) {
	personID := uuid.UUID{0xab}.String()
	valid := "rating[" + uuid.NewString() + "]=8"
	cases := []string{
		"rating[not-a-uuid]=7", "rating[" + personID + "]=NaN", "rating[" + personID + "]=Inf",
		"rating[" + personID + "]=-1", "rating[" + personID + "]=7.45", "rating[" + personID + "]=11", "rating[" + personID + "]=abc",
		"rating[" + personID + "]=7&rating[" + personID + "]=8", "rating[" + personID + "=7",
		"rating[" + personID + "]=7&rating[" + strings.ToUpper(personID) + "]=8",
	}
	for _, body := range cases {
		t.Run(body, func(t *testing.T) {
			entry := &model.Entry{ID: uuid.New()}
			ratings := &stubRatingRepo{}
			h := &RatingHandler{ratingRepo: ratings, entryRepo: &stubEntryRepo{entries: []*model.Entry{entry}}}
			rec := putRatings(h, entry.ID.String(), valid+"&"+body)
			if rec.Code != http.StatusBadRequest || len(ratings.batches) != 0 {
				t.Fatalf("status=%d batches=%v", rec.Code, ratings.batches)
			}
		})
	}
}

func TestRatingBatchMetrics(t *testing.T) {
	entry := &model.Entry{ID: uuid.New()}
	first, second, deleted := uuid.UUID{1}, uuid.UUID{2}, uuid.UUID{3}
	mixed := url.Values{
		"rating[" + first.String() + "]":   {"0"},
		"rating[" + second.String() + "]":  {"10"},
		"rating[" + deleted.String() + "]": {""},
	}
	deletion := url.Values{"rating[" + deleted.String() + "]": {""}}
	boundaries := []model.RatingChange{
		{PersonID: first, Score: new(0.0)},
		{PersonID: second, Score: new(10.0)},
		{PersonID: deleted},
	}
	mixedBatch := []ratingBatch{{entry.ID, boundaries}}
	deleteBatch := []ratingBatch{{entry.ID, []model.RatingChange{{PersonID: deleted}}}}

	// Only submitted scores count, even when the batch also clears a rating.
	success := map[string]float64{`{result="success"}`: 2}
	failure := map[string]float64{`{result="failure"}`: 2}
	unknown := map[string]float64{`{result="unknown"}`: 2}
	none := map[string]float64{}
	canceledCommit := errors.Join(repository.ErrCommitOutcomeUnknown, context.Canceled)
	lostConnection := errors.Join(repository.ErrCommitOutcomeUnknown, errors.New("connection lost"))
	for _, tc := range []struct {
		name                      string
		form                      url.Values
		saveErr, errorAfterCommit error
		wantStatus                int
		wantBatches               []ratingBatch
		wantMetrics               map[string]float64
	}{
		{"committed mixed batch", mixed, nil, nil, 200, mixedBatch, success},
		{"unknown commit after cancellation", mixed, canceledCommit, nil, 200, mixedBatch, unknown},
		{"unknown commit after lost connection", mixed, lostConnection, nil, 500, mixedBatch, unknown},
		{"rolled back batch", mixed, errors.New("write rejected"), nil, 500, mixedBatch, failure},
		{"unknown person", mixed, repository.ErrPersonNotFound, nil, 400, mixedBatch, failure},
		{"entry deleted", mixed, repository.ErrEntryNotFound, nil, 404, mixedBatch, failure},
		{"canceled batch", mixed, context.Canceled, nil, 200, mixedBatch, failure},
		{"refetch failure after commit", mixed, nil, errors.New("read failed"), 500, mixedBatch, success},
		{"deletion only", deletion, nil, nil, 200, deleteBatch, none},
		{"unknown deletion only", deletion, canceledCommit, nil, 200, deleteBatch, none},
		{"failed deletion only", deletion, errors.New("db down"), nil, 500, deleteBatch, none},
		{"empty batch", url.Values{}, nil, nil, 200, nil, none},
		{"omitted ratings", url.Values{"other": {"value"}}, nil, nil, 200, nil, none},
		{"invalid score", url.Values{"rating[" + first.String() + "]": {"11"}}, nil, nil, 400, nil, none},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := metrics.New()
			ratings := &stubRatingRepo{err: tc.saveErr, beforeSave: func() {
				metrictest.AssertCounters(t, m.Handler(), "dejaview_ratings_saved_total", none)
			}}
			entries := &stubEntryRepo{err: tc.errorAfterCommit}
			if tc.errorAfterCommit == nil {
				entries.entries = []*model.Entry{entry}
			}
			h := &RatingHandler{ratingRepo: ratings, entryRepo: entries, personRepo: &stubPersonRepo{}, metrics: m}
			rec := putRatings(h, entry.ID.String(), tc.form.Encode())
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.saveErr != nil && rec.Header().Get("HX-Trigger") != "" {
				t.Error("unexpected success toast on save error")
			}
			if !reflect.DeepEqual(ratings.batches, tc.wantBatches) {
				t.Errorf("submitted batches %v, want %v", ratings.batches, tc.wantBatches)
			}
			metrictest.AssertCounters(t, m.Handler(), "dejaview_ratings_saved_total", tc.wantMetrics)
		})
	}
}
