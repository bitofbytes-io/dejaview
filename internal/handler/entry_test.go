package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/internal/repository"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type stubEntryStore struct {
	updateErr    error
	updateCalls  int
	lastInput    model.UpdateEntryInput
	reorderErr   error
	reorderCalls int
	group        int
	ordered      []uuid.UUID
	deleteErr    error
}

func (s *stubEntryStore) Update(ctx context.Context, id uuid.UUID, input model.UpdateEntryInput) error {
	s.updateCalls++
	s.lastInput = input
	return s.updateErr
}

func (s *stubEntryStore) Delete(ctx context.Context, id uuid.UUID) error {
	return s.deleteErr
}

func (s *stubEntryStore) ReorderEntries(ctx context.Context, groupNumber int, entryIDs []uuid.UUID) error {
	s.reorderCalls++
	s.group, s.ordered = groupNumber, entryIDs
	return s.reorderErr
}

func putEntry(handler *EntryHandler, entryID string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/entries/"+entryID, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	route := chi.NewRouteContext()
	route.URLParams.Add("id", entryID)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, route))
	recorder := httptest.NewRecorder()
	handler.Update(recorder, req)
	return recorder
}

func TestUpdateEntryPicker(t *testing.T) {
	picker := uuid.New()
	for _, tc := range []struct {
		value string
		want  uuid.UUID
	}{{picker.String(), picker}, {"", uuid.Nil}} {
		store := &stubEntryStore{}
		rec := putEntry(&EntryHandler{entryRepo: store}, uuid.NewString(), url.Values{"picked_by_person_id": {tc.value}})
		if got := store.lastInput.PickedByPersonID; rec.Code != http.StatusOK || got == nil || *got != tc.want {
			t.Errorf("picker %q: status=%d picker=%v, want 200 and %s", tc.value, rec.Code, got, tc.want)
		}
	}
}

func TestUpdateEntryRejectsInvalidGroupNumber(t *testing.T) {
	for _, group := range []string{"abc", "1.5", "0", "-2"} {
		t.Run(group, func(t *testing.T) {
			store := &stubEntryStore{}
			handler := &EntryHandler{entryRepo: store}
			recorder := putEntry(handler, uuid.NewString(), url.Values{"group_number": {group}})
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, recorder.Code)
			}
			if store.updateCalls != 0 {
				t.Fatalf("expected no update, got %d calls", store.updateCalls)
			}
			if recorder.Header().Get("HX-Trigger") != "" {
				t.Fatal("expected no success toast")
			}
		})
	}
}

func TestUpdateEntryMapsRepositoryErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"moved", nil, http.StatusOK},
		{"duplicate in target group", repository.ErrEntryExistsInGroup, http.StatusConflict},
		{"numbering changed", repository.ErrGroupNumberingChanged, http.StatusConflict},
		{"missing entry", repository.ErrEntryNotFound, http.StatusNotFound},
		{"invalid target group", repository.ErrInvalidGroup, http.StatusBadRequest},
		{"unknown picker", repository.ErrPersonNotFound, http.StatusBadRequest},
		{"unexpected", errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &stubEntryStore{updateErr: tc.err}
			handler := &EntryHandler{entryRepo: store}
			recorder := putEntry(handler, uuid.NewString(), url.Values{"group_number": {"3"}})
			if recorder.Code != tc.want {
				t.Fatalf("expected status %d, got %d", tc.want, recorder.Code)
			}
			if store.lastInput.PickedByPersonID != nil {
				t.Error("group-only update changed picker")
			}
			if store.lastInput.GroupNumber == nil || *store.lastInput.GroupNumber != 3 {
				t.Fatalf("expected group 3 to be passed, got %v", store.lastInput.GroupNumber)
			}
			hasToast := strings.Contains(recorder.Header().Get("HX-Trigger"), "Entry updated!")
			if hasToast != (tc.want == http.StatusOK) {
				t.Fatalf("success toast present=%v for status %d", hasToast, recorder.Code)
			}
		})
	}
}

func TestDeleteEntryMapsRepositoryErrors(t *testing.T) {
	cases := []struct {
		name         string
		err          error
		want         int
		wantRedirect string
	}{
		{"deleted", nil, http.StatusOK, "/"},
		{"missing entry", repository.ErrEntryNotFound, http.StatusNotFound, ""},
		{"unexpected", errors.New("boom"), http.StatusInternalServerError, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := &EntryHandler{entryRepo: &stubEntryStore{deleteErr: tc.err}}
			entryID := uuid.NewString()
			req := httptest.NewRequest(http.MethodDelete, "/api/entries/"+entryID, nil)
			route := chi.NewRouteContext()
			route.URLParams.Add("id", entryID)
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, route))
			recorder := httptest.NewRecorder()
			handler.Delete(recorder, req)
			if recorder.Code != tc.want {
				t.Fatalf("expected status %d, got %d", tc.want, recorder.Code)
			}
			if got := recorder.Result().Header.Get("HX-Redirect"); got != tc.wantRedirect {
				t.Fatalf("HX-Redirect = %q, want %q", got, tc.wantRedirect)
			}
			hasToast := strings.Contains(recorder.Header().Get("HX-Trigger"), "Entry deleted!")
			if hasToast != (tc.want == http.StatusOK) {
				t.Fatalf("success toast present=%v for status %d", hasToast, recorder.Code)
			}
		})
	}
}

func TestReorderMapsRepositoryErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"saved", nil, http.StatusOK},
		{"group changed", repository.ErrReorderMismatch, http.StatusConflict},
		{"unexpected", errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &stubEntryStore{reorderErr: tc.err}
			handler := &EntryHandler{entryRepo: store}
			ids := []uuid.UUID{uuid.New(), uuid.New()}
			body := `{"entry_ids":["` + ids[0].String() + `","` + ids[1].String() + `"]}`
			req := httptest.NewRequest(http.MethodPost, "/api/groups/2/reorder", strings.NewReader(body))
			route := chi.NewRouteContext()
			route.URLParams.Add("num", "2")
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, route))
			recorder := httptest.NewRecorder()
			handler.Reorder(recorder, req)
			if store.group != 2 || !slices.Equal(store.ordered, ids) {
				t.Errorf("reorder group %d ids %v, want group 2 ids %v", store.group, store.ordered, ids)
			}
			if recorder.Code != tc.want {
				t.Fatalf("expected status %d, got %d", tc.want, recorder.Code)
			}
		})
	}
}

func TestUpdateEntryGroupVersion(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    int
	}{{"7", http.StatusOK}, {"-1", http.StatusBadRequest}, {"abc", http.StatusBadRequest}} {
		t.Run(tc.version, func(t *testing.T) {
			store := &stubEntryStore{}
			rec := putEntry(&EntryHandler{entryRepo: store}, uuid.NewString(), url.Values{"group_number": {"3"}, "group_version": {tc.version}})
			if rec.Code != tc.want {
				t.Fatalf("status=%d want=%d", rec.Code, tc.want)
			}
			if tc.want == http.StatusOK {
				if store.lastInput.GroupVersion == nil || *store.lastInput.GroupVersion != 7 {
					t.Fatalf("lost version: %+v", store.lastInput)
				}
			} else if store.updateCalls != 0 {
				t.Fatal("invalid version reached repository")
			}
		})
	}
}
