package repository

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/test-support/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEntryRejectsLegacyGroupGapPostgres(t *testing.T) {
	ctx, pool := testdb.Open(t)
	repo := NewEntryRepository(pool)
	first := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "First"), 1)
	third := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Third"), 2)
	if _, err := pool.Exec(ctx, "UPDATE entries SET group_number = 3 WHERE id = $1", third.ID); err != nil {
		t.Fatal(err)
	}

	gap := 2
	if err := repo.CheckGroup(ctx, gap); !errors.Is(err, ErrInvalidGroup) {
		t.Errorf("check gap: expected ErrInvalidGroup, got %v", err)
	}
	if _, err := repo.Create(ctx, model.CreateEntryInput{MovieID: first.MovieID, GroupNumber: gap}); !errors.Is(err, ErrInvalidGroup) {
		t.Fatalf("create in gap: expected ErrInvalidGroup, got %v", err)
	}
	for _, id := range []uuid.UUID{first.ID, third.ID} {
		if err := repo.Update(ctx, id, model.UpdateEntryInput{GroupNumber: &gap}); !errors.Is(err, ErrInvalidGroup) {
			t.Fatalf("move into gap: expected ErrInvalidGroup, got %v", err)
		}
	}
}

func TestEntryUpdateMovesGroupPostgres(t *testing.T) {
	ctx, pool := testdb.Open(t)
	repo := NewEntryRepository(pool)

	shared := insertTestMovie(t, ctx, pool, "Shared")
	a := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "A"), 1)
	b := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "B"), 1)
	sharedInOne := createTestEntry(t, ctx, repo, shared, 1)
	createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "C"), 2)
	createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "D"), 2)
	createTestEntry(t, ctx, repo, shared, 2)

	// b sits at position 2 in group 1; group 2 already holds positions 1..3.
	target := 2
	if err := repo.Update(ctx, b.ID, model.UpdateEntryInput{GroupNumber: &target}); err != nil {
		t.Fatalf("move entry: %v", err)
	}
	if group, position := entryGroupAndPosition(t, ctx, pool, b.ID); group != 2 || position != 4 {
		t.Fatalf("moved entry at group=%d position=%d, want group=2 position=4", group, position)
	}

	// Moving into a group that already has the movie is a conflict and leaves the entry alone.
	err := repo.Update(ctx, sharedInOne.ID, model.UpdateEntryInput{GroupNumber: &target})
	if !errors.Is(err, ErrEntryExistsInGroup) {
		t.Fatalf("expected ErrEntryExistsInGroup, got %v", err)
	}
	if group, position := entryGroupAndPosition(t, ctx, pool, sharedInOne.ID); group != 1 || position != 3 {
		t.Fatalf("conflicting entry changed to group=%d position=%d", group, position)
	}

	// Updating to the current group keeps the position.
	same := 1
	if err := repo.Update(ctx, a.ID, model.UpdateEntryInput{GroupNumber: &same}); err != nil {
		t.Fatal(err)
	}
	if group, position := entryGroupAndPosition(t, ctx, pool, a.ID); group != 1 || position != 1 {
		t.Fatalf("same-group update moved entry to group=%d position=%d", group, position)
	}

	// Moving past the next new group would leave a gap, so it is rejected.
	for _, invalid := range []int{0, 4} {
		if err := repo.Update(ctx, a.ID, model.UpdateEntryInput{GroupNumber: &invalid}); !errors.Is(err, ErrInvalidGroup) {
			t.Fatalf("move to group %d: expected ErrInvalidGroup, got %v", invalid, err)
		}
	}
	if group, position := entryGroupAndPosition(t, ctx, pool, a.ID); group != 1 || position != 1 {
		t.Fatalf("rejected move changed entry to group=%d position=%d", group, position)
	}

	// An unknown picker is rejected and rolls back the move with it.
	next := 3
	unknown := uuid.New()
	if err := repo.Update(ctx, a.ID, model.UpdateEntryInput{GroupNumber: &next, PickedByPersonID: &unknown}); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("expected ErrPersonNotFound, got %v", err)
	}
	if group, position := entryGroupAndPosition(t, ctx, pool, a.ID); group != 1 || position != 1 {
		t.Fatalf("unknown picker left entry at group=%d position=%d", group, position)
	}

	// Moving to the next new group starts at position 1 and still applies picked_by.
	var picker uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM persons ORDER BY initial LIMIT 1`).Scan(&picker); err != nil {
		t.Fatal(err)
	}
	if err := repo.Update(ctx, a.ID, model.UpdateEntryInput{GroupNumber: &next, PickedByPersonID: &picker}); err != nil {
		t.Fatal(err)
	}
	moved, err := repo.GetByID(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.GroupNumber != 3 || moved.Position != 1 || moved.PickedByPersonID == nil || *moved.PickedByPersonID != picker {
		t.Fatalf("unexpected moved entry: group=%d position=%d picked_by=%v", moved.GroupNumber, moved.Position, moved.PickedByPersonID)
	}

	// A blank picker should clear the column without moving the entry.
	if err := repo.Update(ctx, a.ID, model.UpdateEntryInput{PickedByPersonID: &uuid.Nil}); err != nil {
		t.Fatal(err)
	}
	if cleared, err := repo.GetByID(ctx, a.ID); err != nil || cleared == nil || cleared.PickedByPersonID != nil || cleared.GroupNumber != 3 {
		t.Fatalf("after clearing picker: entry=%+v err=%v", cleared, err)
	}

	// The moved entry does not count toward the next new group, so the only
	// entry of the last group cannot skip ahead and leave its group empty.
	skip := 4
	if err := repo.Update(ctx, a.ID, model.UpdateEntryInput{GroupNumber: &skip}); !errors.Is(err, ErrInvalidGroup) {
		t.Fatalf("expected ErrInvalidGroup moving the last group's only entry ahead, got %v", err)
	}

	if err := repo.Update(ctx, uuid.New(), model.UpdateEntryInput{GroupNumber: &target}); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("expected ErrEntryNotFound, got %v", err)
	}
	if err := repo.Update(ctx, uuid.New(), model.UpdateEntryInput{PickedByPersonID: &picker}); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("expected ErrEntryNotFound without a group change, got %v", err)
	}
}

func TestEntryUpdateConcurrentMovesPostgres(t *testing.T) {
	ctx, pool := testdb.Open(t)
	repo := NewEntryRepository(pool)

	insertTestEntry(t, ctx, pool, insertTestMovie(t, ctx, pool, "Target resident"), 9)
	const movers = 8
	ids := make([]uuid.UUID, movers)
	for i := range ids {
		// Each mover starts at position 1 of its own group, colliding with the target's position 1.
		insertTestEntry(t, ctx, pool, insertTestMovie(t, ctx, pool, "Source resident"), i+1)
		ids[i] = createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Mover"), i+1).ID
	}

	target := 9
	var wg sync.WaitGroup
	errs := make(chan error, movers)
	for _, id := range ids {
		wg.Add(1)
		go func(id uuid.UUID) {
			defer wg.Done()
			errs <- repo.Update(ctx, id, model.UpdateEntryInput{GroupNumber: &target})
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent move failed: %v", err)
		}
	}

	var count, distinct, maxPosition int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*), COUNT(DISTINCT position), MAX(position) FROM entries WHERE group_number = 9`).Scan(&count, &distinct, &maxPosition); err != nil {
		t.Fatal(err)
	}
	if count != movers+1 || distinct != count || maxPosition != count {
		t.Fatalf("group 9 has count=%d distinct positions=%d max=%d", count, distinct, maxPosition)
	}
}

// waitForBlockedWriter waits until this test schema's pending writer is blocked.
// Each test uses a unique application_name so concurrent test processes cannot
// make another schema's lock wait satisfy this check.
func waitForBlockedWriter(t *testing.T, ctx context.Context, pool *pgxpool.Pool, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_locks l
				JOIN pg_stat_activity a ON a.pid = l.pid
				WHERE NOT l.granted AND l.locktype = 'advisory' AND a.datname = current_database()
				  AND a.application_name = current_setting('application_name')
			)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("writer finished before the competing transaction ended: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("writer never blocked behind the competing transaction")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// competingMove moves id to group and leaves the transaction open.
func competingMove(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id uuid.UUID, group int) pgx.Tx {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if err := lockEntryGroups(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err := moveEntryToGroup(ctx, tx, id, group); err != nil {
		t.Fatalf("competing move: %v", err)
	}
	return tx
}

func assertContiguousGroups(t *testing.T, ctx context.Context, pool *pgxpool.Pool, want map[int]int) {
	t.Helper()
	for group, wantCount := range want {
		var count, distinct, minPosition, maxPosition int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*), COUNT(DISTINCT position), MIN(position), MAX(position)
			FROM entries WHERE group_number = $1`, group).Scan(&count, &distinct, &minPosition, &maxPosition); err != nil {
			t.Fatal(err)
		}
		if count != wantCount || distinct != count || minPosition != 1 || maxPosition != count {
			t.Fatalf("group %d has count=%d distinct=%d positions %d..%d, want %d contiguous from 1",
				group, count, distinct, minPosition, maxPosition, wantCount)
		}
	}
}

// The waiting move must use the committed source group even when the request
// originally looked like a same-group update.
func TestEntryUpdateSerializesCompetingMovePostgres(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target int
	}{
		{"move onward", 3},
		{"move back to original group", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, pool := testdb.Open(t)
			repo := NewEntryRepository(pool)
			for group := 1; group <= 3; group++ {
				for range 2 {
					insertTestEntry(t, ctx, pool, insertTestMovie(t, ctx, pool, "Resident"), group)
				}
			}
			contested := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Contested"), 1)
			var picker uuid.UUID
			if err := pool.QueryRow(ctx, "SELECT id FROM persons LIMIT 1").Scan(&picker); err != nil {
				t.Fatal(err)
			}

			tx := competingMove(t, ctx, pool, contested.ID, 2)
			done := make(chan error, 1)
			go func() {
				done <- repo.Update(ctx, contested.ID, model.UpdateEntryInput{GroupNumber: &tc.target, PickedByPersonID: &picker})
			}()
			waitForBlockedWriter(t, ctx, pool, done)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatalf("move after competing move: %v", err)
			}

			entry, err := repo.GetByID(ctx, contested.ID)
			if err != nil || entry == nil {
				t.Fatalf("read contested entry: %+v, %v", entry, err)
			}
			if entry.GroupNumber != tc.target || entry.Position != 3 || entry.PickedByPersonID == nil || *entry.PickedByPersonID != picker {
				t.Fatalf("contested entry at group=%d position=%d picked_by=%v, want group=%d position=3 picked_by=%v",
					entry.GroupNumber, entry.Position, entry.PickedByPersonID, tc.target, picker)
			}
			counts := map[int]int{1: 2, 2: 2, 3: 2}
			counts[tc.target]++
			assertContiguousGroups(t, ctx, pool, counts)
		})
	}
}
