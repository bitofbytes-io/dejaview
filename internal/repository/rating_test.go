package repository

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Each run uses its own schema and applies the actual forward migrations.
func ratingTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return ratingTestPoolWithParams(t, nil)
}

// ratingTestPoolWithParams is ratingTestPool with extra PostgreSQL session
// parameters, such as timezone, set on every connection of this test's pool
// only.
func ratingTestPoolWithParams(t *testing.T, params map[string]string) *pgxpool.Pool {
	t.Helper()
	databaseURL := os.Getenv("DEJAVIEW_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DEJAVIEW_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "rating_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	identifier := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+identifier); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+identifier+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range params {
		config.ConnConfig.RuntimeParams[name] = value
	}
	// Set last so extra parameters cannot point the test at another schema.
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.ConnConfig.RuntimeParams["application_name"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, err := filepath.Glob("../../migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("migrations: %v", err)
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sql := strings.Split(string(content), "-- +goose Down")[0]
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("apply %s: %v", file, err)
		}
	}
	return pool
}

func TestSaveBatchPostgres(t *testing.T) {
	pool := ratingTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	repo := NewRatingRepository(pool)
	var movieID, entryID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO movies(title) VALUES ('Review fixture') RETURNING id`).Scan(&movieID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO entries(movie_id, group_number, position) VALUES ($1,1,1) RETURNING id`, movieID).Scan(&entryID); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `SELECT id FROM persons ORDER BY initial`)
	if err != nil {
		t.Fatal(err)
	}
	people, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatal(err)
	}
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
	original := map[uuid.UUID]float64{people[0]: 3, people[1]: 4, people[2]: 5}
	if err := repo.SaveBatch(ctx, entryID, []model.RatingChange{
		{PersonID: people[0], Score: new(3.0)},
		{PersonID: people[1], Score: new(4.0)},
		{PersonID: people[2], Score: new(5.0)},
	}); err != nil {
		t.Fatal(err)
	}

	// All people pass the upfront check. Only the third statement fails,
	// so PostgreSQL must roll back both the update and the delete.
	err = repo.SaveBatch(ctx, entryID, []model.RatingChange{
		{PersonID: people[0], Score: new(9.0)},
		{PersonID: people[1]},
		{PersonID: people[2], Score: new(11.0)},
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "ratings_score_check" {
		t.Fatalf("expected a rating score constraint violation, got %v", err)
	}
	assertRatings(original)

	for _, score := range []*float64{new(7.0), nil} {
		err = repo.SaveBatch(ctx, entryID, []model.RatingChange{
			{PersonID: people[0], Score: new(9.0)},
			{PersonID: uuid.New(), Score: score},
		})
		if !errors.Is(err, ErrPersonNotFound) {
			t.Fatalf("expected ErrPersonNotFound, got %v", err)
		}
	}
	if err := repo.SaveBatch(ctx, uuid.New(), []model.RatingChange{{PersonID: people[0], Score: new(7.0)}}); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("expected ErrEntryNotFound for a missing entry, got %v", err)
	}
	assertRatings(original)

	if err := repo.SaveBatch(ctx, entryID, []model.RatingChange{
		{PersonID: people[0], Score: new(0.0)},
		{PersonID: people[1]},
		{PersonID: people[3], Score: new(10.0)},
	}); err != nil {
		t.Fatal(err)
	}
	assertRatings(map[uuid.UUID]float64{people[0]: 0, people[2]: 5, people[3]: 10})
}
