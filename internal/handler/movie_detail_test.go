package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type stubDetailEntryRepo struct {
	stubMovieEntryRepo
	entry *model.Entry
	err   error
}

func (s *stubDetailEntryRepo) GetByID(ctx context.Context, id uuid.UUID) (*model.Entry, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.entry != nil && s.entry.ID == id {
		return s.entry, nil
	}
	return nil, nil
}

func getMovieDetail(h *MovieHandler, id string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Get("/movies/{id}", h.MovieDetailPage)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/movies/"+id, nil))
	return rec
}

func TestMovieDetailPageRendersFromStoredMetadata(t *testing.T) {
	person := &model.Person{ID: uuid.New(), Initial: "J", Name: "Jennifer"}
	tmdbID := 949
	entry := &model.Entry{
		ID:      uuid.New(),
		Movie:   &model.Movie{Title: "Heat", TMDBId: &tmdbID, MetadataJSON: []byte(`{"tagline":"A Los Angeles crime saga"}`)},
		Ratings: []*model.Rating{{PersonID: person.ID, Score: 9}},
	}
	tmdbStub := &stubTMDBClient{}
	h := &MovieHandler{
		entryRepo:  &stubDetailEntryRepo{entry: entry},
		personRepo: &stubPersonRepo{persons: []*model.Person{person}},
		tmdbClient: tmdbStub,
	}

	rec := getMovieDetail(h, entry.ID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range []string{"Heat", "A Los Angeles crime saga", "Jennifer", ">9.0</span>"} {
		if !strings.Contains(body, want) {
			t.Errorf("body is missing %q", want)
		}
	}
	if tmdbStub.getCalls != 0 {
		t.Errorf("rendering the page called TMDB %d times, want 0", tmdbStub.getCalls)
	}
}

func TestMovieDetailPageErrors(t *testing.T) {
	tests := []struct {
		name string
		id   string
		repo *stubDetailEntryRepo
		want int
	}{
		{"unknown entry", uuid.NewString(), &stubDetailEntryRepo{}, http.StatusNotFound},
		{"invalid id", "not-a-uuid", &stubDetailEntryRepo{}, http.StatusBadRequest},
		{"repository failure", uuid.NewString(), &stubDetailEntryRepo{err: errors.New("db down")}, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &MovieHandler{entryRepo: tt.repo, personRepo: &stubPersonRepo{}, tmdbClient: &stubTMDBClient{}}
			if rec := getMovieDetail(h, tt.id); rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}
