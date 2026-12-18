package repository

import (
	"errors"
	"maps"
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/test-support/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestSaveBatchPostgres(t *testing.T) {
	ctx, pool := testdb.Open(t)
	repo := NewRatingRepository(pool)
	movieID := insertTestMovie(t, ctx, pool, "Review fixture")
	entryID := createTestEntry(t, ctx, NewEntryRepository(pool), movieID, 1).ID
	people := testPeople(t, ctx, pool)
	assertRatings := func(want map[uuid.UUID]float64) {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT person_id, score FROM ratings WHERE entry_id = $1`, entryID)
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[uuid.UUID]float64)
		var person uuid.UUID
		var score float64
		_, err = pgx.ForEachRow(rows, []any{&person, &score}, func() error {
			got[person] = score
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, want) {
			t.Fatalf("ratings %v, want %v", got, want)
		}
	}
	original := map[uuid.UUID]float64{people["A"]: 3, people["C"]: 4, people["D"]: 5}
	if err := repo.SaveBatch(ctx, entryID, []model.RatingChange{
		{PersonID: people["A"], Score: new(3.0)},
		{PersonID: people["C"], Score: new(4.0)},
		{PersonID: people["D"], Score: new(5.0)},
	}); err != nil {
		t.Fatal(err)
	}

	// All people pass the upfront check. Only the third statement fails,
	// so PostgreSQL must roll back both the update and the delete.
	err := repo.SaveBatch(ctx, entryID, []model.RatingChange{
		{PersonID: people["A"], Score: new(9.0)},
		{PersonID: people["C"]},
		{PersonID: people["D"], Score: new(11.0)},
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "ratings_score_check" {
		t.Fatalf("expected a rating score constraint violation, got %v", err)
	}
	assertRatings(original)

	for _, score := range []*float64{new(7.0), nil} {
		err = repo.SaveBatch(ctx, entryID, []model.RatingChange{
			{PersonID: people["A"], Score: new(9.0)},
			{PersonID: uuid.New(), Score: score},
		})
		if !errors.Is(err, ErrPersonNotFound) {
			t.Fatalf("expected ErrPersonNotFound, got %v", err)
		}
		if err := repo.SaveBatch(ctx, uuid.New(), []model.RatingChange{{PersonID: people["A"], Score: score}}); !errors.Is(err, ErrEntryNotFound) {
			t.Fatalf("missing entry with score %v: got %v, want ErrEntryNotFound", score, err)
		}
	}
	assertRatings(original)

	if err := repo.SaveBatch(ctx, entryID, []model.RatingChange{
		{PersonID: people["A"], Score: new(0.0)},
		{PersonID: people["C"]},
		{PersonID: people["J"], Score: new(10.0)},
	}); err != nil {
		t.Fatal(err)
	}
	assertRatings(map[uuid.UUID]float64{people["A"]: 0, people["D"]: 5, people["J"]: 10})
}
