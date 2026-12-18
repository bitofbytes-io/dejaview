package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/config"
	"github.com/drywaters/dejaview/internal/handler"
	"github.com/drywaters/dejaview/internal/metrics"
	"github.com/drywaters/dejaview/internal/session"
	"github.com/drywaters/dejaview/test-support/metrictest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestProtectedRoutesRequireLogin(t *testing.T) {
	router := NewRouter(&config.Config{APIToken: "api-token"}, Dependencies{})
	id := "0b0a8f5e-2d86-4a46-8f0c-5e0d3f2f6f11"
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/people", http.StatusSeeOther},
		{http.MethodPost, "/people", http.StatusUnauthorized},
		{http.MethodPost, "/people/" + id, http.StatusUnauthorized},
		{http.MethodPost, "/people/" + id + "/delete", http.StatusUnauthorized},
		{http.MethodPut, "/api/entries/" + id + "/ratings", http.StatusUnauthorized},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Origin", "http://example.com")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != tc.want {
			t.Errorf("%s %s: status %d, want %d", tc.method, tc.path, recorder.Code, tc.want)
		}
	}
}

func panicForTest(http.ResponseWriter, *http.Request) { panic("test recovery") }

// TestRouterRecordsMetrics sends requests through the real router and checks
// the metrics listener's handler sees route patterns and login failures, and
// that the public router does not serve /metrics.
func TestRouterRecordsMetrics(t *testing.T) {
	m := metrics.New()
	m.EntryAdded("success")
	m.RatingsSaved("success", 2)
	m.TMDBLookup("movie", "not_found")
	db := pingerFunc(func(context.Context) error { return nil })
	router := NewRouter(&config.Config{APIToken: "api-token"}, Dependencies{DB: db, Metrics: m})
	router.Get("/panic/{id}", panicForTest)

	id := "0b0a8f5e-2d86-4a46-8f0c-5e0d3f2f6f11"
	login := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"api_key": {"wrong"}}.Encode()))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	login.Header.Set("Origin", "http://example.com")
	updatePerson := httptest.NewRequest(http.MethodPost, "/people/"+id, nil)
	updatePerson.Header.Set("Origin", "http://example.com")
	for _, tc := range []struct {
		req  *http.Request
		want int
	}{
		{httptest.NewRequest(http.MethodGet, "/panic/"+id, nil), http.StatusInternalServerError},
		{updatePerson, http.StatusUnauthorized},
		{httptest.NewRequest(http.MethodGet, "/metrics", nil), http.StatusNotFound},
		{httptest.NewRequest(http.MethodGet, "/no-such-page", nil), http.StatusNotFound},
		{httptest.NewRequest(http.MethodGet, "/health", nil), http.StatusOK},
		{login, http.StatusSeeOther},
	} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, tc.req)
		if recorder.Code != tc.want {
			t.Fatalf("%s %s: status %d, want %d", tc.req.Method, tc.req.URL.Path, recorder.Code, tc.want)
		}
	}

	body := metrictest.Scrape(t, m.Handler())
	for _, want := range []string{
		`http_requests_total{method="GET",route="/panic/{id}",status="500"} 1`,
		`http_requests_total{method="POST",route="/people/{id}",status="401"} 1`,
		`http_requests_total{method="POST",route="/login",status="303"} 1`,
		`http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`dejaview_login_failures_total{reason="invalid_key"} 1`,
		`dejaview_entries_added_total{result="success"} 1`,
		`dejaview_ratings_saved_total{result="success"} 2`,
		`dejaview_tmdb_lookups_total{operation="movie",result="not_found"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q", want)
		}
	}
	for _, unwanted := range []string{id, "/no-such-page", `route="/health"`, `route="/metrics"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("metrics contain %q", unwanted)
		}
	}
}

type pingerFunc func(ctx context.Context) error

func (f pingerFunc) Ping(ctx context.Context) error { return f(ctx) }

// TestHealthRoutesSkipLogin checks that probes reach /health and /ready
// without a session.
func TestHealthRoutesSkipLogin(t *testing.T) {
	closed, err := pgxpool.New(t.Context(), "host=localhost")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	up := pingerFunc(func(context.Context) error { return nil })
	down := pingerFunc(func(context.Context) error { return errors.New("private database error") })
	const degraded = `{"status":"degraded","db":"error"}` + "\n"
	for _, tc := range []struct {
		name, path        string
		db                handler.Pinger
		status            int
		contentType, body string
	}{
		{"health", "/health", up, http.StatusOK, "text/plain; charset=utf-8", "ok"},
		{"health with database down", "/health", down, http.StatusOK, "text/plain; charset=utf-8", "ok"},
		{"ready", "/ready", up, http.StatusOK, "application/json", `{"status":"ok","db":"ok"}` + "\n"},
		{"ready with database down", "/ready", down, http.StatusServiceUnavailable, "application/json", degraded},
		{"ready with closed pool", "/ready", closed, http.StatusServiceUnavailable, "application/json", degraded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := NewRouter(&config.Config{APIToken: "api-token"}, Dependencies{DB: tc.db})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.status || rec.Body.String() != tc.body {
				t.Errorf("got %d %q, want %d %q", rec.Code, rec.Body.String(), tc.status, tc.body)
			}
			if got := rec.Result().Header.Get("Content-Type"); got != tc.contentType {
				t.Errorf("Content-Type %q, want %q", got, tc.contentType)
			}
		})
	}
}

// The session package covers the old signature format. Here we verify that
// the router applies the configured epoch to a real session.
func TestRouterAppliesSessionEpoch(t *testing.T) {
	cookie, err := session.NewManager("api-token", time.Hour, false, 0).NewCookie()
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		epoch int64
		want  int
	}{
		// The handler rejects the entry ID only after Auth let the request in.
		{0, http.StatusBadRequest},
		{1, http.StatusUnauthorized},
	} {
		router := NewRouter(&config.Config{APIToken: "api-token", SessionEpoch: tc.epoch}, Dependencies{})
		req := httptest.NewRequest(http.MethodDelete, "/api/entries/not-a-uuid", nil)
		req.Header.Set("Origin", "http://example.com")
		req.AddCookie(cookie)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != tc.want {
			t.Fatalf("epoch %d: status %d, want %d", tc.epoch, recorder.Code, tc.want)
		}
	}
}
