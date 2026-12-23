package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestHandlersRejectInvalidID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		method  string
		handler http.HandlerFunc
		want    string
	}{
		{"update entry", http.MethodPut, (&EntryHandler{}).Update, "Invalid entry ID\n"},
		{"delete entry", http.MethodDelete, (&EntryHandler{}).Delete, "Invalid entry ID\n"},
		{"movie detail", http.MethodGet, (&MovieHandler{}).MovieDetailPage, "Invalid entry ID\n"},
		{"save ratings", http.MethodPut, (&RatingHandler{}).SaveRatings, "Invalid entry ID\n"},
		{"update person", http.MethodPost, (&PeopleHandler{}).Update, "Invalid person ID\n"},
		{"delete person", http.MethodPost, (&PeopleHandler{}).Delete, "Invalid person ID\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := chi.NewRouter()
			router.MethodFunc(tc.method, "/{id}", tc.handler)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(tc.method, "/not-a-uuid", nil))
			if w.Code != http.StatusBadRequest || w.Body.String() != tc.want {
				t.Fatalf("got %d %q, want 400 %q", w.Code, w.Body.String(), tc.want)
			}
		})
	}
}
