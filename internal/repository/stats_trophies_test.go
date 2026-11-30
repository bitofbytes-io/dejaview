package repository

import (
	"context"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

// TestTrophyRatingThresholdPostgres checks the SQL rule against
// model.TrophyRatingThreshold as the family shrinks: all but one person must
// rate a movie, and with one or two people a single rating is enough.
func TestTrophyRatingThresholdPostgres(t *testing.T) {
	pool := ratingTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	entries := NewEntryRepository(pool)
	stats := NewStatsRepository(pool)

	var movieID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO movies(title) VALUES ('Alien') RETURNING id`).Scan(&movieID); err != nil {
		t.Fatal(err)
	}
	entry, err := entries.Create(ctx, model.CreateEntryInput{MovieID: movieID, GroupNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	// Seeded people, rated in this order: D, J, C, A.
	order := []string{"D", "J", "C", "A"}
	setRaters := func(raters int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `DELETE FROM ratings`); err != nil {
			t.Fatal(err)
		}
		for _, initial := range order[:raters] {
			if _, err := pool.Exec(ctx, `INSERT INTO ratings(person_id, entry_id, score) SELECT id, $1, 7 FROM persons WHERE initial = $2`, entry.ID, initial); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, people := range []int{4, 3, 2, 1} {
		// Remove people from the end of the order, so the raters remain.
		if _, err := pool.Exec(ctx, `DELETE FROM ratings WHERE person_id IN (SELECT id FROM persons WHERE initial = ANY($1))`, order[people:]); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM persons WHERE initial = ANY($1)`, order[people:]); err != nil {
			t.Fatal(err)
		}
		threshold := model.TrophyRatingThreshold(people)
		for raters := 0; raters <= people; raters++ {
			setRaters(raters)
			want := 0
			if raters > 0 && raters >= threshold {
				want = 1
			}
			_, _, got, err := stats.GetSummaryStats(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%d of %d people rated: counted %d, want %d", raters, people, got, want)
			}
		}
	}
}

// TestAdvantageHolderEdgesPostgres covers the advantage before a second group
// exists, after a move empties the group before the current one, and when the
// previous group's last entry has no picker.
func TestAdvantageHolderEdgesPostgres(t *testing.T) {
	pool := ratingTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	entries := NewEntryRepository(pool)
	stats := NewStatsRepository(pool)

	check := func(wantGroup int) {
		t.Helper()
		holder, group, err := stats.GetAdvantageHolder(ctx)
		if err != nil || holder != nil || group != wantGroup {
			t.Fatalf("advantage holder=%+v group=%d err=%v, want nil in group %d", holder, group, err, wantGroup)
		}
	}
	var picker model.Person
	if err := pool.QueryRow(ctx, `SELECT id, initial, name, color FROM persons ORDER BY initial LIMIT 1`).Scan(&picker.ID, &picker.Initial, &picker.Name, &picker.Color); err != nil {
		t.Fatal(err)
	}
	add := func(title string, group int) uuid.UUID {
		t.Helper()
		var movieID uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO movies(title) VALUES ($1) RETURNING id`, title).Scan(&movieID); err != nil {
			t.Fatal(err)
		}
		entry, err := entries.Create(ctx, model.CreateEntryInput{MovieID: movieID, GroupNumber: group})
		if err != nil {
			t.Fatal(err)
		}
		return entry.ID
	}

	check(0) // no entries
	add("Alien", 1)
	check(0) // only group 1
	brazil := add("Brazil", 2)
	add("Cube", 3)
	// Moving group 2's only entry to the end of group 1 empties group 2, so
	// the previous group is now group 1, where Brazil was picked last.
	group1 := 1
	if err := entries.Update(ctx, brazil, model.UpdateEntryInput{GroupNumber: &group1, PickedByPersonID: &picker.ID}); err != nil {
		t.Fatal(err)
	}
	// Assert the holder after group compaction: the emptied group 2 is gone,
	// so the advantage holder is read from group 1's last-picked entry.
	holder, group, err := stats.GetAdvantageHolder(ctx)
	if err != nil || group != 1 || holder == nil || *holder != picker {
		t.Fatalf("advantage holder=%+v group=%d err=%v, want %s in group 1", holder, group, err, picker.Initial)
	}
	add("Dune", 3) // the original group 3 was compacted to group 2
	check(2)       // group 2's last entry has no picker
}
