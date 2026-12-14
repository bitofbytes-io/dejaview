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
	entry := &model.Entry{ID: uuid.New()}
	id := entry.ID.String()
	deleted, added, updated := uuid.UUID{1}, uuid.UUID{2}, uuid.UUID{3}
	unchanged, unrated := uuid.UUID{4}, uuid.UUID{5}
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
	}{
		{"invalid entry ID", "not-a-uuid", form.Encode(), nil, http.StatusBadRequest, nil},
		{"missing entry", id, form.Encode(), nil, http.StatusNotFound, nil},
		{"missing after refetch", id, "", []*model.Entry{entry}, http.StatusNotFound, nil},
		{"untouched ratings", id, untouched, []*model.Entry{entry, entry}, http.StatusOK, nil},
		{"only edited ratings", id, form.Encode(), []*model.Entry{entry, entry}, http.StatusOK, []ratingBatch{{entry.ID, edits}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ratings := &stubRatingRepo{}
			h := &RatingHandler{ratingRepo: ratings, entryRepo: &stubEntryRepo{entries: tc.entries}, personRepo: &stubPersonRepo{}}
			rec := putRatings(h, tc.id, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			if !reflect.DeepEqual(ratings.batches, tc.want) {
				t.Errorf("submitted batches %v, want %v", ratings.batches, tc.want)
			}
			// The outerHTML replacement must retain the target ID.
			if tc.status == http.StatusOK && !strings.HasPrefix(strings.TrimSpace(rec.Body.String()), `<div class="card" id="ratings-section">`) {
				t.Fatalf("expected ratings card fragment root, got %q", rec.Body.String())
			}
		})
	}
}

func TestSaveRatings_InvalidBatchDoesNotWrite(t *testing.T) {
	personID := uuid.UUID{0xab}.String()
	valid := "rating[" + uuid.NewString() + "]=8"
	cases := []string{
		"rating[not-a-uuid]=7", "rating[" + personID + "]=NaN", "rating[" + personID + "]=Inf",
		"rating[" + personID + "]=-1", "rating[" + personID + "]=11", "rating[" + personID + "]=abc",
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
				assertDomainMetrics(t, m, "dejaview_ratings_saved_total", none)
			}}
			entries := &stubEntryRepo{entries: []*model.Entry{entry, entry}}
			if tc.errorAfterCommit != nil {
				entries = &stubEntryRepo{entries: []*model.Entry{entry}, err: tc.errorAfterCommit}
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
			assertDomainMetrics(t, m, "dejaview_ratings_saved_total", tc.wantMetrics)
		})
	}
}
