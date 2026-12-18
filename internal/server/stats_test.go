package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/config"
	"github.com/drywaters/dejaview/internal/repository"
	"github.com/drywaters/dejaview/internal/session"
	"github.com/drywaters/dejaview/test-support/testdb"
)

func TestStatsPageFamilyTotals(t *testing.T) {
	ctx, pool := testdb.Open(t)
	// Two movies, only one family-rated. Each total should be distinct.
	_, err := pool.Exec(ctx, `
		INSERT INTO movies (title, runtime_minutes) VALUES ('Alien', 117), ('Heat', 170);
		INSERT INTO entries (movie_id, group_number, position)
			SELECT id, 1, row_number() OVER (ORDER BY title) FROM movies;
		INSERT INTO ratings (entry_id, person_id, score)
			SELECT e.id, p.id, 8 FROM entries e CROSS JOIN persons p
			WHERE e.position = 1 ORDER BY p.initial LIMIT 3;`)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{APIToken: "test-token"}
	router := New(cfg, pool, nil, nil, nil, nil, repository.NewStatsRepository(pool), nil, nil).Router()
	cookie, err := session.NewManager(cfg.APIToken, time.Hour, false, 0).NewCookie()
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/stats", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /stats returned %d", rec.Code)
	}
	body := strings.Join(strings.Fields(rec.Body.String()), " ")
	for label, value := range map[string]string{
		"Movies Watched":      "2",
		"Movie Time Together": "4h 47m",
		"Family-Rated Movies": "1",
	} {
		if !strings.Contains(body, `<strong>`+value+`</strong> <span class="family-total-label">`+label+`</span>`) {
			t.Errorf("missing %s total %s", label, value)
		}
	}
}
