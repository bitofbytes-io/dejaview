package repository

import (
	"context"
	"math"
	"testing"

	"github.com/drywaters/dejaview/test-support/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testPeople(t *testing.T, ctx context.Context, pool *pgxpool.Pool) map[string]uuid.UUID {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT initial, id FROM persons`)
	if err != nil {
		t.Fatal(err)
	}
	people := map[string]uuid.UUID{}
	var initial string
	var id uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&initial, &id}, func() error {
		people[initial] = id
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return people
}

func testRater(t *testing.T, ctx context.Context, pool *pgxpool.Pool, people map[string]uuid.UUID) func(uuid.UUID, map[string]float64) {
	return func(entryID uuid.UUID, scores map[string]float64) {
		t.Helper()
		for initial, score := range scores {
			if _, err := pool.Exec(ctx, `INSERT INTO ratings(person_id, entry_id, score) VALUES ($1, $2, $3)`, people[initial], entryID, score); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestStatsRepositoryPostgres covers the family-rated filtering shared by the
// Trophy Room queries: only entries rated by all but one family member count
// toward rating averages and the top list, while runtime totals use every pick.
func TestStatsRepositoryPostgres(t *testing.T) {
	ctx, pool := testdb.Open(t)
	entries := NewEntryRepository(pool)
	stats := NewStatsRepository(pool)

	people := testPeople(t, ctx, pool)
	rate := testRater(t, ctx, pool, people)

	addEntry := func(title string, runtime *int, group int, picker *uuid.UUID) uuid.UUID {
		t.Helper()
		var movieID uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO movies(title, runtime_minutes) VALUES ($1, $2) RETURNING id`, title, runtime).Scan(&movieID); err != nil {
			t.Fatal(err)
		}
		return createTestEntryWithPicker(t, ctx, entries, movieID, group, picker).ID
	}
	minutes := func(m int) *int { return &m }

	d, j := people["D"], people["J"]
	alien := addEntry("Alien", minutes(100), 1, &d)
	rate(alien, map[string]float64{"D": 8, "J": 6, "C": 7, "A": 9}) // avg 7.5
	brazil := addEntry("Brazil", minutes(120), 1, &j)
	rate(brazil, map[string]float64{"D": 4, "J": 5, "C": 6, "A": 5}) // avg 5
	partial := addEntry("Cube", nil, 2, &d)
	rate(partial, map[string]float64{"D": 10, "J": 5.5}) // Would win both average and spread, but only 2 of 4 rated it.
	addEntry("Dune", minutes(90), 2, nil)
	eraserhead := addEntry("Eraserhead", minutes(80), 2, &d)
	rate(eraserhead, map[string]float64{"D": 6, "J": 8, "C": 4}) // 3 of 4 counts: avg 6

	trophies, err := stats.GetTrophyStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		avgGiven, avgReceived              float64
		given, picks, runtime, runtimePick int
	}
	// D's picks average per movie, (7.5 + 6) / 2, so the 3-rating Eraserhead
	// weighs the same as the 4-rating Alien; pooling the 7 scores would give
	// 48/7.
	expected := map[string]want{
		"D": {avgGiven: 6, given: 3, avgReceived: 6.75, picks: 2, runtime: 180, runtimePick: 2},
		"J": {avgGiven: 19.0 / 3, given: 3, avgReceived: 5, picks: 1, runtime: 120, runtimePick: 1},
		"C": {avgGiven: 17.0 / 3, given: 3},
		"A": {avgGiven: 7, given: 2},
	}
	if len(trophies) != len(expected) {
		t.Fatalf("got %d trophy rows, want %d", len(trophies), len(expected))
	}
	for i, stat := range trophies {
		if i > 0 && trophies[i-1].Person.Name > stat.Person.Name {
			t.Fatalf("trophy rows not ordered by name: %s before %s", trophies[i-1].Person.Name, stat.Person.Name)
		}
		w := expected[stat.Person.Initial]
		got := want{stat.AvgRatingGiven, stat.AvgRatingReceived, stat.RatingsGiven, stat.FullyRatedPicks, stat.TotalRuntimePicked, stat.PicksWithKnownRuntime}
		if math.Abs(got.avgGiven-w.avgGiven) > 1e-9 || math.Abs(got.avgReceived-w.avgReceived) > 1e-9 ||
			got.given != w.given || got.picks != w.picks || got.runtime != w.runtime || got.runtimePick != w.runtimePick {
			t.Fatalf("%s: got %+v, want %+v", stat.Person.Initial, got, w)
		}
	}

	// Contrarian gaps compare each family-rated score with the average of
	// everyone else's scores on that movie. D: Alien |8-22/3|, Brazil
	// |4-16/3|, Eraserhead |6-6|; the 2-of-4 Cube does not count.
	gaps := map[string]struct {
		gap   float64
		count int
	}{
		"D": {2.0 / 3, 3},
		"J": {5.0 / 3, 3},
		"C": {5.0 / 3, 3},
		"A": {1, 2},
	}
	for _, stat := range trophies {
		w := gaps[stat.Person.Initial]
		if math.Abs(stat.AvgRatingGap-w.gap) > 1e-9 || stat.GapRatings != w.count {
			t.Fatalf("%s: rating gap %v over %d, want %v over %d", stat.Person.Initial, stat.AvgRatingGap, stat.GapRatings, w.gap, w.count)
		}
	}

	// Eraserhead's 4 to 8 beats Alien's 6 to 9; Cube's split is not family-rated.
	divisive, err := stats.GetMostDivisiveMovie(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if divisive == nil || divisive.EntryID != eraserhead || divisive.Title != "Eraserhead" || divisive.LowScore != 4 || divisive.HighScore != 8 {
		t.Fatalf("most divisive = %+v, want Eraserhead 4 to 8", divisive)
	}

	top, err := stats.GetTopRatedMovies(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 3 || top[0].Entry.ID != alien || top[1].Entry.ID != eraserhead || top[2].Entry.ID != brazil {
		t.Fatalf("unexpected top movies: %+v", top)
	}
	if top[1].AverageRating != 6 {
		t.Fatalf("3-of-4 movie averages its ratings: got %v, want 6", top[1].AverageRating)
	}
	if top[0].AverageRating != 7.5 || top[0].Entry.Movie.Title != "Alien" || top[0].Entry.PickedByPerson == nil || top[0].Entry.PickedByPerson.Initial != "D" {
		t.Fatalf("unexpected top movie: %+v", top[0])
	}
	if limited, err := stats.GetTopRatedMovies(ctx, 1); err != nil || len(limited) != 1 {
		t.Fatalf("limit not applied: %d rows, err=%v", len(limited), err)
	}

	page, release, err := stats.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	watched, runtime, fullyRated, err := page.GetSummaryStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if watched != 5 || runtime != 390 || fullyRated != 3 {
		t.Fatalf("summary watched=%d runtime=%d fullyRated=%d, want 5/390/3", watched, runtime, fullyRated)
	}

	// The advantage goes to whoever picked the last entry of the group
	// before the current (highest) one.
	holder, group, err := stats.GetAdvantageHolder(ctx)
	if err != nil || group != 1 || holder == nil || holder.Initial != "J" {
		t.Fatalf("advantage holder=%+v group=%d err=%v, want J in group 1", holder, group, err)
	}

	// The threshold follows the number of people: with a fifth person, a
	// movie needs 4 ratings, so the 3-of-4 Eraserhead drops out until
	// someone else rates it.
	var eve uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO persons (initial, name) VALUES ('E', 'Eve') RETURNING id`).Scan(&eve); err != nil {
		t.Fatal(err)
	}
	people["E"] = eve
	// The page that already read four-person totals must keep the same
	// eligibility rules even if someone joins before rankings are read.
	if ranked, err := page.GetTopRatedMovies(ctx, 5); err != nil || len(ranked) != fullyRated || ranked[1].Entry.ID != eraserhead {
		t.Fatalf("rankings changed within one page: %+v (err %v)", ranked, err)
	}
	if _, _, fullyRated, err := stats.GetSummaryStats(ctx); err != nil || fullyRated != 2 {
		t.Fatalf("family rated with five people = %d (err %v), want 2", fullyRated, err)
	}
	if top, err := stats.GetTopRatedMovies(ctx, 5); err != nil || len(top) != 2 || top[0].Entry.ID != alien || top[1].Entry.ID != brazil {
		t.Fatalf("top movies with five people = %+v (err %v), want Alien and Brazil", top, err)
	}
	rate(eraserhead, map[string]float64{"E": 10}) // 4 of 5: avg 7
	if top, err := stats.GetTopRatedMovies(ctx, 5); err != nil || len(top) != 3 || top[1].Entry.ID != eraserhead || top[1].AverageRating != 7 {
		t.Fatalf("top movies after Eve rates Eraserhead = %+v (err %v), want it second at 7", top, err)
	}
}
