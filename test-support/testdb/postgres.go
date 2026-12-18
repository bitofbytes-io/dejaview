// Package testdb builds a migrated PostgreSQL schema for an individual test.
package testdb

import (
	"context"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/drywaters/dejaview/migrations"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// Open returns a bounded test context and an isolated pool. It skips tests
// without a database URL and registers cleanup for the pool and schema.
func Open(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	return OpenWithParams(t, nil)
}

// OpenWithParams applies session settings such as timezone to every connection.
func OpenWithParams(t *testing.T, params map[string]string) (context.Context, *pgxpool.Pool) {
	t.Helper()
	ctx, pool, provider := openSchema(t, params)
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx, pool
}

// OpenAt prepares a historical schema and returns the provider for upgrades.
func OpenAt(t *testing.T, version int64) (context.Context, *pgxpool.Pool, *goose.Provider) {
	t.Helper()
	ctx, pool, provider := openSchema(t, nil)
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatal(err)
	}
	return ctx, pool, provider
}

func openSchema(t *testing.T, params map[string]string) (context.Context, *pgxpool.Pool, *goose.Provider) {
	t.Helper()
	databaseURL := os.Getenv("DEJAVIEW_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DEJAVIEW_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "dejaview_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	maps.Copy(config.ConnConfig.RuntimeParams, params)
	// Set last so extra parameters cannot point the test at another schema.
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.ConnConfig.RuntimeParams["application_name"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	testCtx, stop := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(stop)
	return testCtx, pool, provider
}
