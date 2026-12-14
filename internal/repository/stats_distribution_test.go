package repository

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"
)

// TestRatingDistributionsPostgres covers the per-person score histogram:
// whole-point buckets with halves rounding up, exact means, every rating
// counting, and people with no ratings left out.
func TestRatingDistributionsPostgres(t *testing.T) {
	pool := ratingTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	entries := NewEntryRepository(pool)
	stats := NewStatsRepository(pool)

	if got, err := stats.GetRatingDistributions(ctx); err != nil || len(got) != 0 {
		t.Fatalf("distributions with no ratings = %+v (err %v), want none", got, err)
	}

	people := testPeople(t, ctx, pool)
	rate := testRater(t, ctx, pool, people)

	// Each movie contributes even partial ratings. A rates nothing.
	for i, scores := range []map[string]float64{
		{"D": 8, "J": 5, "C": 6.5},
		{"D": 8, "C": 6.5},
		{"D": 7.5},
		{"D": 7.4},
		{"D": 0},
		{"D": 10},
	} {
		movieID := insertTestMovie(t, ctx, pool, fmt.Sprintf("Movie %d", i))
		entry := createTestEntry(t, ctx, entries, movieID, 1)
		rate(entry.ID, scores)
	}

	got, err := stats.GetRatingDistributions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		count   int
		mean    float64
		buckets map[int]int
	}
	expected := map[string]want{
		"D": {count: 6, mean: (8 + 8 + 7.5 + 7.4 + 0 + 10) / 6, buckets: map[int]int{0: 1, 7: 1, 8: 3, 10: 1}},
		"J": {count: 1, mean: 5, buckets: map[int]int{5: 1}},
		"C": {count: 2, mean: 6.5, buckets: map[int]int{7: 2}},
	}
	if len(got) != len(expected) {
		t.Fatalf("got %d distributions, want %d: %+v", len(got), len(expected), got)
	}
	for i, dist := range got {
		if i > 0 && got[i-1].Person.Name > dist.Person.Name {
			t.Fatalf("distributions not ordered by name: %s before %s", got[i-1].Person.Name, dist.Person.Name)
		}
		w, ok := expected[dist.Person.Initial]
		if !ok {
			t.Fatalf("unexpected distribution for %s", dist.Person.Initial)
		}
		if dist.Count != w.count || math.Abs(dist.Mean-w.mean) > 1e-9 {
			t.Fatalf("%s: count %d mean %v, want %d and %v", dist.Person.Initial, dist.Count, dist.Mean, w.count, w.mean)
		}
		for bucket, n := range dist.Buckets {
			if n != w.buckets[bucket] {
				t.Fatalf("%s: bucket %d holds %d, want %d (%v)", dist.Person.Initial, bucket, n, w.buckets[bucket], dist.Buckets)
			}
		}
	}
}
