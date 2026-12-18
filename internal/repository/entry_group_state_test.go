package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/test-support/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEntryRejectsStaleDashboardVersionPostgres(t *testing.T) {
	for _, removed := range []int{2, 4} {
		t.Run(fmt.Sprintf("remove-%d", removed), func(t *testing.T) {
			ctx, pool := testdb.Open(t)
			repo := NewEntryRepository(pool)
			entries := make([]*model.Entry, 4)
			for i := range entries {
				entries[i] = createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Resident"), i+1)
			}
			_, state, err := repo.ListDashboard(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.Delete(ctx, entries[removed-1].ID); err != nil {
				t.Fatal(err)
			}
			// Group 3 still exists; group 4 is now the valid next new group. Neither
			// should accept an old selection after its meaning changed.
			target := 3
			if removed == 4 {
				target = 4
			}
			movie := insertTestMovie(t, ctx, pool, "Stale add")
			_, err = repo.Create(ctx, model.CreateEntryInput{MovieID: movie, GroupNumber: target, GroupVersion: &state.Version})
			if !errors.Is(err, ErrGroupNumberingChanged) {
				t.Fatalf("stale create: %v", err)
			}
			err = repo.Update(ctx, entries[0].ID, model.UpdateEntryInput{GroupNumber: &target, GroupVersion: &state.Version})
			if !errors.Is(err, ErrGroupNumberingChanged) {
				t.Fatalf("stale move: %v", err)
			}
			current, err := repo.GroupState(ctx)
			if err != nil || current.Version != state.Version+1 {
				t.Fatalf("state after deletion: %+v, %v", current, err)
			}
			if _, err := repo.Create(ctx, model.CreateEntryInput{MovieID: movie, GroupNumber: target, GroupVersion: &current.Version}); err != nil {
				t.Fatalf("fresh add: %v", err)
			}
		})
	}
}

// groupFixture keeps group operations visible in the test while sharing setup.
type groupFixture struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	repo *EntryRepository
}

func newGroupFixture(t *testing.T) groupFixture {
	t.Helper()
	ctx, pool := testdb.Open(t)
	return groupFixture{t, ctx, pool, NewEntryRepository(pool)}
}

func (f groupFixture) add(group int) uuid.UUID {
	f.t.Helper()
	movie := insertTestMovie(f.t, f.ctx, f.pool, "Pick")
	return createTestEntry(f.t, f.ctx, f.repo, movie, group).ID
}

func (f groupFixture) remove(id uuid.UUID) {
	f.t.Helper()
	if err := f.repo.Delete(f.ctx, id); err != nil {
		f.t.Fatal(err)
	}
}

func (f groupFixture) checkState(capacity int, version int64) []*model.Entry {
	f.t.Helper()
	entries, state, err := f.repo.ListDashboard(f.ctx)
	if err != nil || state.Capacity(1) != capacity || state.Capacity(2) != 9 || state.Version != version {
		f.t.Fatalf("dashboard state %+v, err=%v, want capacity=%d version=%d", state, err, capacity, version)
	}
	return entries
}

func TestEntryHistoricalCapacityPostgres(t *testing.T) {
	seed := func(t *testing.T, size int) (groupFixture, uuid.UUID) {
		t.Helper()
		f := newGroupFixture(t)
		first := f.add(1)
		for range size {
			f.add(2)
		}
		return f, first
	}
	checkCompacted := func(t *testing.T, f groupFixture) {
		t.Helper()
		entries := f.checkState(9, 1)
		if len(entries) != 9 {
			t.Fatalf("compacted first group contains %d movies, want 9", len(entries))
		}
		for _, entry := range entries {
			if entry.GroupNumber != 1 {
				t.Fatalf("group %d was not compacted to 1", entry.GroupNumber)
			}
		}
	}
	t.Run("delete first", func(t *testing.T) {
		f, first := seed(t, 9)
		f.remove(first)
		checkCompacted(t, f)
	})
	t.Run("move first", func(t *testing.T) {
		f, first := seed(t, 8)
		if err := f.repo.Update(f.ctx, first, model.UpdateEntryInput{GroupNumber: new(2)}); err != nil {
			t.Fatal(err)
		}
		checkCompacted(t, f)
	})
	t.Run("rollback", func(t *testing.T) {
		f, first := seed(t, 9)
		err := f.repo.Update(f.ctx, first, model.UpdateEntryInput{GroupNumber: new(2), PickedByPersonID: new(uuid.New())})
		if !errors.Is(err, ErrPersonNotFound) {
			t.Fatalf("rollback: %v", err)
		}
		f.checkState(8, 0)
	})
	t.Run("delete part of first", func(t *testing.T) {
		f, first := seed(t, 9)
		f.add(1)
		f.remove(first)
		f.checkState(8, 0)
	})
	t.Run("delete middle", func(t *testing.T) {
		f, _ := seed(t, 9)
		middle := f.add(3)
		f.add(4)
		f.remove(middle)
		f.checkState(8, 1)
	})
	t.Run("delete only group", func(t *testing.T) {
		f, first := seed(t, 0)
		f.remove(first)
		f.checkState(9, 1)
		f.add(1)
		f.checkState(9, 1)
	})
}

// Build the pre-015 schema with legal legacy gaps, then apply the actual Up
// migration. A later compaction must not give a normal group the historical
// eight-pick capacity just because its display number becomes 1.
func TestEntryGroupStateLegacyUpgradePostgres(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		firstGroup, size, capacity int
	}{
		{"historical group already absent", 2, 9, 9},
		{"historical group remains", 1, 8, 8},
		{"fresh database", 0, 0, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, pool, provider := testdb.OpenAt(t, 14)
			for i := 0; i < tc.size; i++ {
				insertTestEntry(t, ctx, pool, insertTestMovie(t, ctx, pool, "Legacy pick"), tc.firstGroup)
			}
			var last uuid.UUID
			if tc.size > 0 {
				insertTestEntry(t, ctx, pool, insertTestMovie(t, ctx, pool, "Last legacy pick"), 3)
				if err := pool.QueryRow(ctx, "SELECT id FROM entries WHERE group_number=3").Scan(&last); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := provider.UpTo(ctx, 15); err != nil {
				t.Fatal(err)
			}
			repo := NewEntryRepository(pool)
			initial, err := repo.GroupState(ctx)
			if err != nil || initial.Version != 0 || initial.Capacity(1) != tc.capacity {
				t.Fatalf("upgrade state=%+v err=%v; want version=0 capacity=%d", initial, err, tc.capacity)
			}
			wantVersion := int64(0)
			if last != uuid.Nil {
				if err := repo.Delete(ctx, last); err != nil {
					t.Fatal(err)
				}
				wantVersion = 1
			}
			entries, state, err := repo.ListDashboard(ctx)
			if err != nil || len(entries) != tc.size || state.Version != wantVersion || state.Capacity(1) != tc.capacity {
				t.Fatalf("after compaction entries=%d state=%+v err=%v; want entries=%d version=%d capacity=%d", len(entries), state, err, tc.size, wantVersion, tc.capacity)
			}
			for _, entry := range entries {
				if entry.GroupNumber != 1 {
					t.Fatalf("legacy group did not compact to 1: %+v", entry)
				}
			}
		})
	}
}
