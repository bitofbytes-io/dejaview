package repository

import (
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/test-support/testdb"
	"github.com/google/uuid"
)

// TestListDashboardPostgres covers the dashboard snapshot: newest group
// first, display order within each group, and each entry's movie, picker and
// ratings.
func TestListDashboardPostgres(t *testing.T) {
	ctx, pool := testdb.Open(t)
	repo := NewEntryRepository(pool)

	people := testPeople(t, ctx, pool)

	g1a := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "One A"), 1)
	g1b := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "One B"), 1)
	g2a := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Two A"), 2)
	g3 := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Three"), 3)
	g2b := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Two B"), 2)
	g2c := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Two C"), 2)
	if err := repo.ReorderEntries(ctx, 2, []uuid.UUID{g2b.ID, g2c.ID, g2a.ID}); err != nil {
		t.Fatal(err)
	}
	picker := people["C"]
	if err := repo.Update(ctx, g3.ID, model.UpdateEntryInput{PickedByPersonID: &picker}); err != nil {
		t.Fatal(err)
	}
	rate := testRater(t, ctx, pool, people)
	rate(g2c.ID, map[string]float64{"D": 8, "A": 6, "C": 7})

	entries, _, err := repo.ListDashboard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []uuid.UUID{g3.ID, g2b.ID, g2c.ID, g2a.ID, g1b.ID, g1a.ID}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d", len(entries), len(want))
	}
	for i, entry := range entries {
		if entry.ID != want[i] {
			t.Fatalf("entry %d is %s (%s), want %s", i, entry.ID, entry.Movie.Title, want[i])
		}
	}
	if picked := entries[0].PickedByPerson; picked == nil || picked.ID != picker || entries[0].Movie.Title != "Three" {
		t.Fatalf("group 3 entry movie=%q picker=%+v", entries[0].Movie.Title, picked)
	}
	if entries[3].PickedByPerson != nil || entries[3].Ratings != nil {
		t.Fatalf("unpicked, unrated entry has picker=%+v ratings=%v", entries[3].PickedByPerson, entries[3].Ratings)
	}

	initials := func(entry *model.Entry) string {
		var got string
		for _, rating := range entry.Ratings {
			got += rating.Person.Initial
		}
		return got
	}
	if got := initials(entries[2]); got != "ACD" {
		t.Fatalf("listed ratings by %q, want ACD", got)
	}
	single, err := repo.GetByID(ctx, g2c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := initials(single); got != "ACD" || single.Movie.Title != "Two C" {
		t.Fatalf("GetByID ratings by %q for %q, want ACD for Two C", got, single.Movie.Title)
	}
}

func TestDashboardMoviePreviewPostgres(t *testing.T) {
	ctx, pool := testdb.Open(t)
	repo := NewEntryRepository(pool)
	id := insertTestMovie(t, ctx, pool, "Movie with a backdrop")
	_, err := pool.Exec(ctx, `UPDATE movies SET runtime_minutes=95, synopsis='Long description',
		metadata_json='{"backdrop_path":"/scene.jpg","tagline":"Movie tagline"}' WHERE id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
	createTestEntry(t, ctx, repo, id, 1)
	entries, _, err := repo.ListDashboard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	movie := entries[0].Movie
	meta := movie.Metadata()
	if movie.FormattedRuntime() != "1h 35m" || meta.BackdropPath != "/scene.jpg" {
		t.Fatalf("missing preview information for %+v", movie)
	}
	if meta.Tagline != "" || movie.Synopsis != nil {
		t.Fatal("dashboard loaded detail-only fields")
	}
}
