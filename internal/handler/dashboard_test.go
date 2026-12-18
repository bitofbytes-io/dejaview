package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/middleware"
	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/internal/session"
	"github.com/google/uuid"
)

type stubDashboardEntries struct {
	entries []*model.Entry
	state   model.EntryGroupState
	err     error
}

func (s *stubDashboardEntries) ListDashboard(ctx context.Context) ([]*model.Entry, model.EntryGroupState, error) {
	return s.entries, s.state, s.err
}

func dashboardEntry(group int, title string, raters ...*model.Person) *model.Entry {
	entry := &model.Entry{ID: uuid.New(), GroupNumber: group, Movie: &model.Movie{Title: title}}
	for _, person := range raters {
		entry.Ratings = append(entry.Ratings, &model.Rating{PersonID: person.ID, Person: person, Score: 7})
	}
	return entry
}

func TestDashboardGroupPicker(t *testing.T) {
	manager := session.NewManager("fixture-only", time.Hour, false, 0)
	cookie, err := manager.NewCookie()
	if err != nil {
		t.Fatal(err)
	}
	compacted := make([]*model.Entry, 9)
	for i := range compacted {
		compacted[i] = dashboardEntry(1, "Compacted normal pick")
	}
	for _, tc := range []struct {
		name string
		repo stubDashboardEntries
		want []string
	}{
		{
			name: "empty",
			want: []string{`<option value="1" selected>Group 1 (new)</option>`},
		},
		{
			name: "highest group",
			repo: stubDashboardEntries{entries: []*model.Entry{dashboardEntry(3, "Cube"), dashboardEntry(1, "Alien")}},
			want: []string{`<option value="3" selected>Group 3 (1)`, `<option value="4">+ New group</option>`},
		},
		{
			name: "compacted first group",
			repo: stubDashboardEntries{entries: compacted, state: model.EntryGroupState{Version: 7, FirstGroupCapacity: 9}},
			want: []string{"9 out of 9", `data-group-version="7"`},
		},
	} {
		h := &DashboardHandler{entryRepo: &tc.repo, personRepo: &stubPersonRepo{}}
		for path, serve := range map[string]http.HandlerFunc{"/": h.DashboardPage, "/dashboard-content": h.DashboardContent} {
			t.Run(tc.name+path, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.AddCookie(cookie)
				rec := httptest.NewRecorder()
				middleware.Auth(manager)(serve).ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d", rec.Code)
				}
				body := rec.Body.String()
				for _, want := range tc.want {
					if !strings.Contains(body, want) {
						t.Errorf("missing %q", want)
					}
				}
				if strings.Contains(body, "9 out of 8") {
					t.Error("compacted group used historical capacity")
				}
			})
		}
	}
}

func TestDashboardNeedsRatingFilter(t *testing.T) {
	dan := &model.Person{ID: uuid.New(), Initial: "D", Name: "Dan", Color: "cyan"}
	jen := &model.Person{ID: uuid.New(), Initial: "J", Name: "Jen", Color: "rose"}
	cal := &model.Person{ID: uuid.New(), Initial: "C", Name: "Caleb", Color: "amber"}
	entries := []*model.Entry{
		dashboardEntry(2, "Heat", dan, cal),
		dashboardEntry(2, "Alien", cal),
		dashboardEntry(1, "Coco", dan, jen, cal),
	}
	h := &DashboardHandler{
		entryRepo:  &stubDashboardEntries{entries: entries},
		personRepo: &stubPersonRepo{persons: []*model.Person{cal, dan, jen}},
	}

	all := []string{`value="" selected>Anyone`, "Heat", "Alien", "Coco"}
	for _, tc := range []struct {
		name, query, cookie string
		movieCount          int
		wantInOrder         []string
	}{
		{"unfiltered", "", "", 3, []string{
			`href="/?needs=D"`, `class="nudge-count">1<`, `href="/?needs=J"`, `class="nudge-count">2<`,
			`id="group-2"`, "2 out of 9", "Heat", "Alien",
			`id="group-1"`, "1 out of 8", "Coco",
		}},
		{"query overrides cookie", "?needs=j", "D", 2, []string{`value="J" selected>Jen`, "Heat", "Alien"}},
		{"cookie default", "", "D", 1, []string{"2 out of 9", "Alien"}},
		{"caught up", "?needs=C", "", 0, []string{"Caleb has rated every movie.", "Show all movies"}},
		{"clear", "?needs=", "D", 3, all},
		{"unknown", "?needs=Z", "D", 3, all},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/dashboard-content"+tc.query, nil)
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: meCookie, Value: tc.cookie})
			}
			rec := httptest.NewRecorder()
			h.DashboardContent(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			body := rec.Body.String()
			if strings.Contains(body, `href="/?needs=C"`) {
				t.Error("waiting line lists Caleb, who rated every movie")
			}
			if got := strings.Count(body, `href="/movies/`); got != tc.movieCount {
				t.Errorf("got %d movies, want %d", got, tc.movieCount)
			}
			for _, want := range tc.wantInOrder {
				var found bool
				_, body, found = strings.Cut(body, want)
				if !found {
					t.Fatalf("missing or out of order: %q", want)
				}
			}
		})
	}
}

func TestDashboardReturns500WhenEntriesFail(t *testing.T) {
	handler := &DashboardHandler{entryRepo: &stubDashboardEntries{err: errors.New("db down")}, personRepo: &stubPersonRepo{}}
	for path, serve := range map[string]http.HandlerFunc{
		"/":                  handler.DashboardPage,
		"/dashboard-content": handler.DashboardContent,
	} {
		recorder := httptest.NewRecorder()
		serve(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("%s: status %d, want 500", path, recorder.Code)
		}
		if strings.Contains(recorder.Body.String(), "group-section") {
			t.Fatalf("%s: rendered groups despite the error", path)
		}
	}
}

func TestDashboardCookiePrivacy(t *testing.T) {
	person := &model.Person{ID: uuid.New(), Initial: "A", Name: "Viewer", Color: "cyan"}
	type cookieCase struct{ name, query, cookie, want string }
	common := []cookieCase{
		{"absent", "", "", "none"},
		{"set", "?needs=a", "", "set"},
		{"clear query", "?needs=", "A", "clear"},
	}
	parsing := []cookieCase{
		{"read", "", "A", "none"},
		{"unknown query", "?needs=Z", "A", "clear"},
		{"invalid escape", "", "%ZZ", "clear"},
		{"invalid syntax", "", "\"unterminated", "clear"},
		{"unknown or deleted person", "", "Z", "clear"},
		{"blank", "", "%20", "clear"},
	}
	for _, secure := range []bool{false, true} {
		h := &DashboardHandler{entryRepo: &stubDashboardEntries{}, personRepo: &stubPersonRepo{persons: []*model.Person{person}}, secureCookies: secure}
		for path, serve := range map[string]http.HandlerFunc{"/": h.DashboardPage, "/dashboard-content": h.DashboardContent} {
			cases := common
			if path == "/" && !secure {
				cases = append(cases, parsing...)
			}
			for _, tc := range cases {
				t.Run(fmt.Sprintf("%s/%s/secure=%t", path, tc.name, secure), func(t *testing.T) {
					req := httptest.NewRequest(http.MethodGet, path+tc.query, nil)
					if tc.cookie != "" {
						req.Header.Set("Cookie", meCookie+"="+tc.cookie)
					}
					rec := httptest.NewRecorder()
					rec.Header().Add("Vary", "Accept-Encoding")
					rec.Header().Set("X-Preserved", "yes")
					serve(rec, req)
					assertDashboardResponse(t, rec.Result(), secure, tc.want)
				})
			}
		}
	}
}

func assertDashboardResponse(t *testing.T, res *http.Response, secure bool, want string) {
	t.Helper()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("dashboard returned %d", res.StatusCode)
	}
	if res.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatal("missing private cache policy")
	}
	vary := strings.Join(res.Header.Values("Vary"), ",")
	if !strings.Contains(vary, "Cookie") || !strings.Contains(vary, "Accept-Encoding") || res.Header.Get("X-Preserved") != "yes" {
		t.Fatalf("headers not preserved: %v", res.Header)
	}
	cookies := res.Cookies()
	if want == "none" {
		if len(cookies) != 0 {
			t.Fatalf("unexpected cookie: %v", cookies)
		}
		return
	}
	if len(cookies) != 1 {
		t.Fatalf("cookies = %v", cookies)
	}
	c := cookies[0]
	if c.Name != meCookie || c.Path != "/" || !c.HttpOnly || c.Secure != secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie flags: %+v", c)
	}
	if want == "clear" && (c.Value != "" || c.MaxAge != -1) {
		t.Fatalf("not cleared: %+v", c)
	}
	if want == "set" && (c.Value != "A" || c.MaxAge != meCookieMaxAge) {
		t.Fatalf("not set: %+v", c)
	}
}
