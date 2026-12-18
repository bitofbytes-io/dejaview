package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/drywaters/dejaview/internal/metrics"
	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/internal/repository"
	"github.com/drywaters/dejaview/internal/tmdb"
	"github.com/drywaters/dejaview/test-support/metrictest"
	"github.com/google/uuid"
)

func TestSearchTMDBRendersAddForm(t *testing.T) {
	client := &stubTMDBClient{results: []tmdb.SearchResult{{ID: 348, Title: "Alien"}}}
	h := &MovieHandler{tmdbClient: client}
	rec := httptest.NewRecorder()
	h.SearchTMDB(rec, httptest.NewRequest(http.MethodGet, "/api/tmdb/search?q=+alien+", nil))
	if rec.Code != http.StatusOK || client.query != "alien" {
		t.Fatalf("status=%d query=%q", rec.Code, client.query)
	}
	for _, want := range []string{
		"Alien", `hx-post="/api/tmdb/add"`, `name="tmdb_id"`, `value="348"`,
		"group_number", "group_version",
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("search result missing %q", want)
		}
	}
}

func TestSearchTMDBRejectsOverlongQuery(t *testing.T) {
	handler := NewMovieHandler(nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/tmdb/search?q="+strings.Repeat("a", 121), nil)
	recorder := httptest.NewRecorder()

	handler.SearchTMDB(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, recorder.Code)
	}
}

type stubMovieRepo struct {
	existing    uuid.UUID
	createdID   uuid.UUID
	getErr      error
	createErr   error
	created     []model.CreateMovieInput
	getByTMDBID []int
}

func (s *stubMovieRepo) LookupIDByTMDBID(ctx context.Context, tmdbID int) (uuid.UUID, bool, error) {
	s.getByTMDBID = append(s.getByTMDBID, tmdbID)
	return s.existing, s.existing != uuid.Nil, s.getErr
}

func (s *stubMovieRepo) Create(ctx context.Context, input model.CreateMovieInput) (uuid.UUID, error) {
	s.created = append(s.created, input)
	if s.createErr != nil {
		return uuid.Nil, s.createErr
	}
	s.createdID = uuid.New()
	return s.createdID, nil
}

type stubMovieEntryRepo struct {
	state        model.EntryGroupState
	stateErr     error
	checkVersion bool
	beforeCreate func()
	checkErr     error
	createErr    error
	created      []model.CreateEntryInput
}

func (s *stubMovieEntryRepo) GroupState(ctx context.Context) (model.EntryGroupState, error) {
	return s.state, s.stateErr
}

func (s *stubMovieEntryRepo) CheckGroup(ctx context.Context, group int) error {
	if s.checkErr != nil {
		return s.checkErr
	}
	if group < 1 {
		return repository.ErrInvalidGroup
	}
	return nil
}

func (s *stubMovieEntryRepo) GetByID(ctx context.Context, id uuid.UUID) (*model.Entry, error) {
	return nil, nil
}

func (s *stubMovieEntryRepo) Create(ctx context.Context, input model.CreateEntryInput) (*model.Entry, error) {
	if s.beforeCreate != nil {
		s.beforeCreate()
	}
	s.created = append(s.created, input)
	if s.checkVersion && (input.GroupVersion == nil || *input.GroupVersion != s.state.Version) {
		return nil, repository.ErrGroupNumberingChanged
	}
	if s.createErr != nil {
		return nil, s.createErr
	}
	return &model.Entry{ID: uuid.New(), MovieID: input.MovieID, GroupNumber: input.GroupNumber}, nil
}

type stubTMDBClient struct {
	query     string
	results   []tmdb.SearchResult
	beforeGet func()
	details   *tmdb.MovieDetails
	err       error
	getCalls  int
}

func (s *stubTMDBClient) Search(ctx context.Context, query string) (*tmdb.SearchResponse, error) {
	s.query = query
	return &tmdb.SearchResponse{Results: s.results}, nil
}

func (s *stubTMDBClient) GetMovie(ctx context.Context, tmdbID int) (*tmdb.MovieDetails, error) {
	s.getCalls++
	if s.beforeGet != nil {
		s.beforeGet()
	}
	return s.details, s.err
}

func postAddFromTMDB(handler *MovieHandler, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/tmdb/add", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	handler.AddFromTMDB(recorder, req)
	return recorder
}

func TestAddFromTMDBCreatesMovieAndEntry(t *testing.T) {
	poster := "/alien.jpg"
	movies := &stubMovieRepo{}
	entries := &stubMovieEntryRepo{state: model.EntryGroupState{Version: 7}}
	client := &stubTMDBClient{details: &tmdb.MovieDetails{ID: 348, Title: "Alien", ReleaseDate: "1979-05-25", PosterPath: &poster, Runtime: 117}}
	handler := &MovieHandler{movieRepo: movies, entryRepo: entries, tmdbClient: client}

	recorder := postAddFromTMDB(handler, url.Values{"tmdb_id": {"348"}, "group_number": {"4"}})

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	if client.getCalls != 1 || len(movies.created) != 1 {
		t.Fatalf("expected one TMDB fetch and movie create, got fetches=%d creates=%d", client.getCalls, len(movies.created))
	}
	created := movies.created[0]
	if created.Title != "Alien" || created.TMDBId == nil || *created.TMDBId != 348 ||
		created.ReleaseYear == nil || *created.ReleaseYear != 1979 ||
		created.PosterURL == nil || *created.PosterURL != "https://image.tmdb.org/t/p/w500/alien.jpg" || len(created.MetadataJSON) == 0 ||
		created.RuntimeMinutes == nil || *created.RuntimeMinutes != 117 {
		t.Fatalf("unexpected movie input: %+v", created)
	}
	if len(entries.created) != 1 || entries.created[0].MovieID != movies.createdID || entries.created[0].GroupNumber != 4 ||
		entries.created[0].GroupVersion == nil || *entries.created[0].GroupVersion != 7 {
		t.Fatalf("unexpected entry input: %+v", entries.created)
	}
}

func TestAddFromTMDBStoresZeroRuntimeAsUnknown(t *testing.T) {
	movies := &stubMovieRepo{}
	client := &stubTMDBClient{details: &tmdb.MovieDetails{ID: 99, Title: "Untimed", Runtime: 0}}
	handler := &MovieHandler{movieRepo: movies, entryRepo: &stubMovieEntryRepo{}, tmdbClient: client}

	recorder := postAddFromTMDB(handler, url.Values{"tmdb_id": {"99"}, "group_number": {"1"}})

	if recorder.Code != http.StatusOK || len(movies.created) != 1 {
		t.Fatalf("expected one created movie, got status %d and %d creates", recorder.Code, len(movies.created))
	}
	if runtime := movies.created[0].RuntimeMinutes; runtime != nil {
		t.Fatalf("expected unknown runtime, got %d", *runtime)
	}
}

func TestAddFromTMDBReusesExistingMovie(t *testing.T) {
	existing := uuid.New()
	movies := &stubMovieRepo{existing: existing}
	entries := &stubMovieEntryRepo{}
	client := &stubTMDBClient{}
	handler := &MovieHandler{movieRepo: movies, entryRepo: entries, tmdbClient: client}

	recorder := postAddFromTMDB(handler, url.Values{"tmdb_id": {"348"}, "group_number": {"2"}})

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	if client.getCalls != 0 || len(movies.created) != 0 {
		t.Fatalf("expected no TMDB fetch or movie create, got fetches=%d creates=%d", client.getCalls, len(movies.created))
	}
	if len(entries.created) != 1 || entries.created[0].MovieID != existing || entries.created[0].GroupNumber != 2 {
		t.Fatalf("unexpected entry input: %+v", entries.created)
	}
}

func assertHXTrigger(t *testing.T, got, want string) {
	t.Helper()
	if want == "" {
		if got != "" {
			t.Fatalf("unexpected HX-Trigger: %q", got)
		}
		return
	}

	var gotJSON, wantJSON any
	if err := json.Unmarshal([]byte(got), &gotJSON); err != nil {
		t.Fatalf("invalid HX-Trigger %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &wantJSON); err != nil {
		t.Fatalf("invalid expected HX-Trigger %q: %v", want, err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("HX-Trigger = %s, want %s", got, want)
	}
}

const invalidGroupTrigger = `{"refreshGroups": true, "showToast": {"type": "error", "message": "Pick a group from the list"}}`

func TestAddFromTMDBRejectsInvalidForm(t *testing.T) {
	for _, tc := range []struct {
		tmdbID, group string
		wantMessage   string
		wantTrigger   string
	}{
		{"abc", "1", "Invalid TMDB ID", ""},
		{"348", "", "Invalid group number", invalidGroupTrigger},
		{"348", "nope", "Invalid group number", invalidGroupTrigger},
		{"348", "1.5", "Invalid group number", invalidGroupTrigger},
		{"348", "0", "Invalid group number", invalidGroupTrigger},
		{"348", "-1", "Invalid group number", invalidGroupTrigger},
	} {
		t.Run(tc.tmdbID+"/"+tc.group, func(t *testing.T) {
			h := &MovieHandler{entryRepo: &stubMovieEntryRepo{}}
			rec := postAddFromTMDB(h, url.Values{"tmdb_id": {tc.tmdbID}, "group_number": {tc.group}})
			if rec.Code != http.StatusBadRequest || rec.Body.String() != tc.wantMessage+"\n" {
				t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
			}
			assertHXTrigger(t, rec.Header().Get("HX-Trigger"), tc.wantTrigger)
		})
	}
}

// TestEntryCreationMetrics counts only completed Create attempts and keeps
// unknown commit outcomes separate from known failures.
func TestEntryCreationMetrics(t *testing.T) {
	const (
		added     = `{"showToast": {"message": "Movie added!", "type": "success"}, "refreshGroups": true}`
		duplicate = `{"showToast": {"message": "Already in Group 2", "type": "error"}}`
		changed   = `{"showToast": {"message": "Groups changed; refresh and try again", "type": "error"}, "refreshGroups": true}`
	)
	dbErr := errors.New("db failure")
	details := &tmdb.MovieDetails{ID: 348, Title: "Private title"}
	for _, tc := range []struct {
		name                    string
		cached                  bool
		stateErr, checkErr      error
		lookupErr, movieErr     error
		entryErr                error
		details                 *tmdb.MovieDetails
		tmdbErr                 error
		wantStatus, wantCalls   int
		wantTrigger, wantResult string
	}{
		{name: "new movie", details: details, wantStatus: 200, wantCalls: 1, wantTrigger: added, wantResult: "success"},
		{name: "cached movie", cached: true, wantStatus: 200, wantTrigger: added, wantResult: "success"},
		{name: "unknown commit", cached: true, entryErr: errors.Join(repository.ErrCommitOutcomeUnknown, context.Canceled), wantStatus: 500, wantResult: "unknown"},
		{name: "duplicate", cached: true, entryErr: repository.ErrEntryExistsInGroup, wantStatus: 409, wantTrigger: duplicate, wantResult: "failure"},
		{name: "entry database failure after movie insert", details: details, entryErr: dbErr, wantCalls: 1, wantStatus: 500, wantResult: "failure"},
		{name: "group became invalid", cached: true, entryErr: repository.ErrInvalidGroup, wantStatus: 400, wantTrigger: invalidGroupTrigger, wantResult: "failure"},
		{name: "group numbering changed", cached: true, entryErr: repository.ErrGroupNumberingChanged, wantStatus: 409, wantTrigger: changed, wantResult: "failure"},
		{name: "group state failure", stateErr: dbErr, wantStatus: 500},
		{name: "group check failure", checkErr: dbErr, wantStatus: 500},
		{name: "invalid group before create", checkErr: repository.ErrInvalidGroup, wantStatus: 400, wantTrigger: invalidGroupTrigger},
		{name: "movie lookup failure", lookupErr: dbErr, wantStatus: 500},
		{name: "movie insert failure", details: details, movieErr: dbErr, wantStatus: 500, wantCalls: 1},
		{name: "tmdb failure", tmdbErr: errors.New("tmdb failure"), wantStatus: 500, wantCalls: 1},
		{name: "tmdb not found", wantStatus: 404, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := metrics.New()
			movies := &stubMovieRepo{getErr: tc.lookupErr, createErr: tc.movieErr}
			if tc.cached {
				movies.existing = uuid.New()
			}
			entries := &stubMovieEntryRepo{
				stateErr: tc.stateErr, checkErr: tc.checkErr, createErr: tc.entryErr,
				beforeCreate: func() {
					metrictest.AssertCounters(t, m.Handler(), "dejaview_entries_added_total", map[string]float64{})
				},
			}
			client := &stubTMDBClient{details: tc.details, err: tc.tmdbErr}
			h := &MovieHandler{movieRepo: movies, entryRepo: entries, tmdbClient: client, metrics: m}
			rec := postAddFromTMDB(h, url.Values{"tmdb_id": {"348"}, "group_number": {"2"}})
			if rec.Code != tc.wantStatus || client.getCalls != tc.wantCalls {
				t.Fatalf("status=%d calls=%d", rec.Code, client.getCalls)
			}
			assertHXTrigger(t, rec.Header().Get("HX-Trigger"), tc.wantTrigger)
			if tc.wantCalls == 0 && len(movies.created) != 0 {
				t.Fatal("unexpected movie creation attempt")
			}
			want := map[string]float64{}
			if tc.wantResult != "" {
				want[`{result="`+tc.wantResult+`"}`] = 1
			} else if len(entries.created) != 0 {
				t.Fatal("unexpected entry creation attempt")
			}
			metrictest.AssertCounters(t, m.Handler(), "dejaview_entries_added_total", want)
			// Only the real TMDB client counts its own HTTP requests, never the handler.
			metrictest.AssertCounters(t, m.Handler(), "dejaview_tmdb_lookups_total", map[string]float64{})
		})
	}
}

func TestAddFromTMDBPreservesGroupVersionAcrossLookup(t *testing.T) {
	for _, supplied := range []bool{false, true} {
		t.Run(fmt.Sprint(supplied), func(t *testing.T) {
			entries := &stubMovieEntryRepo{checkVersion: true}
			movies := &stubMovieRepo{}
			client := &stubTMDBClient{details: &tmdb.MovieDetails{Title: "Slow lookup"}, beforeGet: func() { entries.state.Version++ }}
			handler := &MovieHandler{movieRepo: movies, entryRepo: entries, tmdbClient: client}
			form := url.Values{"tmdb_id": {"1"}, "group_number": {"3"}}
			if supplied {
				form.Set("group_version", "0")
			}
			rec := postAddFromTMDB(handler, form)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Header().Get("HX-Trigger"), "refreshGroups") {
				t.Fatalf("stale add status=%d trigger=%s", rec.Code, rec.Header().Get("HX-Trigger"))
			}
			if len(entries.created) != 1 || entries.created[0].GroupVersion == nil || *entries.created[0].GroupVersion != 0 {
				t.Fatalf("lost original group version: %+v", entries.created)
			}
			if strings.Contains(rec.Header().Get("HX-Trigger"), "Movie added!") {
				t.Fatal("stale add reported success")
			}
		})
	}
}

func TestAddFromTMDBRejectsStaleOrInvalidGroupVersionBeforeLookup(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    int
	}{{"0", http.StatusConflict}, {"-1", http.StatusBadRequest}, {"abc", http.StatusBadRequest}, {"9223372036854775808", http.StatusBadRequest}} {
		t.Run(tc.version, func(t *testing.T) {
			entries := &stubMovieEntryRepo{state: model.EntryGroupState{Version: 1}}
			movies := &stubMovieRepo{}
			client := &stubTMDBClient{}
			rec := postAddFromTMDB(&MovieHandler{movieRepo: movies, entryRepo: entries, tmdbClient: client}, url.Values{"tmdb_id": {"1"}, "group_number": {"3"}, "group_version": {tc.version}})
			if rec.Code != tc.want || client.getCalls != 0 || len(movies.getByTMDBID) != 0 || len(entries.created) != 0 {
				t.Fatalf("status=%d calls=%d movies=%d entries=%d", rec.Code, client.getCalls, len(movies.getByTMDBID), len(entries.created))
			}
		})
	}
}
