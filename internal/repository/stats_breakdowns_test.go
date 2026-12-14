package repository

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

// TestGenrePickStatsPostgres covers reading genres from saved TMDB metadata:
// per-picker genre counts, family ratings only for family-rated entries, and
// movies with missing or malformed genre metadata being skipped.
func TestGenrePickStatsPostgres(t *testing.T) {
	pool := ratingTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	entries := NewEntryRepository(pool)
	stats := NewStatsRepository(pool)

	people := testPeople(t, ctx, pool)
	rate := testRater(t, ctx, pool, people)

	addEntry := func(title, metadata string, picker *uuid.UUID) uuid.UUID {
		t.Helper()
		var meta any
		if metadata != "" {
			meta = metadata
		}
		var movieID uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO movies(title, metadata_json) VALUES ($1, $2::jsonb) RETURNING id`, title, meta).Scan(&movieID); err != nil {
			t.Fatal(err)
		}
		return createTestEntryWithPicker(t, ctx, entries, movieID, 1, picker).ID
	}

	d, j, c := people["D"], people["J"], people["C"]
	alien := addEntry("Alien", `{"genres":[{"id":27,"name":"Horror"},{"id":878,"name":"Science Fiction"}]}`, &d)
	rate(alien, map[string]float64{"D": 8, "J": 6, "C": 7, "A": 9}) // avg 7.5
	addEntry("Brazil", `{"genres":[{"id":878,"name":"Science Fiction"},{"id":878,"name":"Science Fiction"}]}`, &d)
	cube := addEntry("Cube", `{"genres":[{"id":27,"name":"Horror"}]}`, &j)
	rate(cube, map[string]float64{"D": 5, "J": 5, "C": 5, "A": 5}) // avg 5
	partial := addEntry("Dune", `{"genres":[{"id":878,"name":"Science Fiction"}]}`, &j)
	rate(partial, map[string]float64{"D": 10}) // 1 of 4: does not count
	addEntry("Eraserhead", `{"genres":[{"id":1,"name":"Drama"}]}`, nil)
	addEntry("Fargo", "", &d)                          // no metadata
	addEntry("Gattaca", `{"title":"Gattaca"}`, &d)     // no genres key
	addEntry("Heat", `{"genres":null}`, &d)            // null genres
	addEntry("Inception", `{"genres":"Thriller"}`, &d) // genres is not an array
	addEntry("Jaws", `{"genres":["Thriller",{"id":2},{"name":"  "},{"name":99},{"name":null},{"name":" Thriller "}]}`, &c)

	got, err := stats.GetGenrePickStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type key struct{ picker, genre string }
	type want struct {
		picks, tagged, rated int
		total                float64
	}
	expected := map[key]want{
		{"Caleb", "Thriller"}:           {picks: 1, tagged: 1},
		{"Daniel", "Horror"}:            {picks: 1, tagged: 2, rated: 1, total: 7.5},
		{"Daniel", "Science Fiction"}:   {picks: 2, tagged: 2, rated: 1, total: 7.5},
		{"Jennifer", "Horror"}:          {picks: 1, tagged: 2, rated: 1, total: 5},
		{"Jennifer", "Science Fiction"}: {picks: 1, tagged: 2},
		{"", "Drama"}:                   {picks: 1, tagged: 1},
	}
	if len(got) != len(expected) {
		t.Fatalf("got %d genre rows, want %d: %+v", len(got), len(expected), got)
	}
	for _, stat := range got {
		k := key{genre: stat.Genre}
		if stat.Person != nil {
			k.picker = stat.Person.Name
			// The Trophy Room colours genre chips by the picker's colour.
			if !model.ValidPersonColor(stat.Person.Color) {
				t.Fatalf("%s has no colour: %+v", stat.Person.Name, stat.Person)
			}
		}
		w, ok := expected[k]
		if !ok {
			t.Fatalf("unexpected genre row %+v", stat)
		}
		if stat.Picks != w.picks || stat.TaggedPicks != w.tagged || stat.RatedPicks != w.rated || math.Abs(stat.RatingTotal-w.total) > 1e-9 {
			t.Fatalf("%v: got picks=%d tagged=%d rated=%d total=%v, want %+v", k, stat.Picks, stat.TaggedPicks, stat.RatedPicks, stat.RatingTotal, w)
		}
	}
}

// TestDecadeStatsPostgres covers grouping watched movies by release decade:
// every entry counts toward its decade's total, only family-rated entries feed
// the average, and movies without a release year are counted apart.
func TestDecadeStatsPostgres(t *testing.T) {
	pool := ratingTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	entries := NewEntryRepository(pool)
	stats := NewStatsRepository(pool)

	people := testPeople(t, ctx, pool)
	rate := testRater(t, ctx, pool, people)

	addEntry := func(title string, year *int) uuid.UUID {
		t.Helper()
		var movieID uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO movies(title, release_year) VALUES ($1, $2) RETURNING id`, title, year).Scan(&movieID); err != nil {
			t.Fatal(err)
		}
		return createTestEntry(t, ctx, entries, movieID, 1).ID
	}
	year := func(y int) *int { return &y }

	got, err := stats.GetDecadeStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Decades) != 0 || got.UnknownYear != 0 {
		t.Fatalf("empty library: got %+v, want no decades", got)
	}

	rate(addEntry("Alien", year(1979)), map[string]float64{"D": 8, "J": 6, "C": 7, "A": 9}) // avg 7.5
	rate(addEntry("Blade Runner", year(1982)), map[string]float64{"D": 9, "J": 9, "C": 9, "A": 9})
	addEntry("Cube", year(1999))                                                         // unrated
	rate(addEntry("Dune", year(1984)), map[string]float64{"D": 10})                      // 1 of 4: does not count
	rate(addEntry("Eraserhead", year(1977)), map[string]float64{"D": 4, "J": 4, "C": 4}) // 3 of 4 counts
	rate(addEntry("Fargo", year(2000)), map[string]float64{"D": 6, "J": 6, "C": 6, "A": 6})
	addEntry("Gattaca", nil)
	rate(addEntry("Heat", nil), map[string]float64{"D": 10, "J": 10, "C": 10, "A": 10}) // rated, but no decade to join
	addEntry("Year Zero", year(0))                                                      // nonpositive year counts as unknown

	got, err = stats.GetDecadeStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.DecadeStat{
		{Decade: 1970, Movies: 2, RatedMovies: 2, AverageRating: (7.5 + 4) / 2},
		{Decade: 1980, Movies: 2, RatedMovies: 1, AverageRating: 9},
		{Decade: 1990, Movies: 1},
		{Decade: 2000, Movies: 1, RatedMovies: 1, AverageRating: 6},
	}
	if len(got.Decades) != len(want) {
		t.Fatalf("got %d decades, want %d: %+v", len(got.Decades), len(want), got.Decades)
	}
	for i, w := range want {
		g := got.Decades[i]
		if g.Decade != w.Decade || g.Movies != w.Movies || g.RatedMovies != w.RatedMovies || math.Abs(g.AverageRating-w.AverageRating) > 1e-9 {
			t.Errorf("decade %d: got %+v, want %+v", w.Decade, g, w)
		}
	}
	if got.UnknownYear != 3 {
		t.Errorf("got %d movies without a release year, want 3", got.UnknownYear)
	}
}
