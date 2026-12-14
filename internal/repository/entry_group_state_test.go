package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

func TestEntryRejectsStaleDashboardVersionPostgres(t *testing.T) {
	for _, removed := range []int{2, 4} {
		t.Run(fmt.Sprintf("remove-%d", removed), func(t *testing.T) {
			pool := ratingTestPool(t)
			ctx := context.Background()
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

func TestEntryHistoricalCapacityPostgres(t *testing.T) {
	for _, operation := range []string{"delete first", "move first", "rollback", "delete part of first", "delete middle", "delete only group"} {
		t.Run(operation, func(t *testing.T) {
			pool := ratingTestPool(t)
			ctx := context.Background()
			repo := NewEntryRepository(pool)
			first := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Historical"), 1)
			secondSize := 9
			if operation == "move first" {
				secondSize = 8
			}
			if operation != "delete only group" {
				for i := 0; i < secondSize; i++ {
					createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Normal"), 2)
				}
			}
			wantCapacity, wantVersion := 8, int64(0)
			switch operation {
			case "delete first", "delete only group":
				if err := repo.Delete(ctx, first.ID); err != nil {
					t.Fatal(err)
				}
				wantCapacity, wantVersion = 9, 1
			case "move first", "rollback":
				target := 2
				input := model.UpdateEntryInput{GroupNumber: &target}
				if operation == "rollback" {
					unknown := uuid.New()
					input.PickedByPersonID = &unknown
				}
				err := repo.Update(ctx, first.ID, input)
				if operation == "rollback" {
					if !errors.Is(err, ErrPersonNotFound) {
						t.Fatalf("rollback: %v", err)
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					wantCapacity, wantVersion = 9, 1
				}
			case "delete part of first":
				createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Other historical"), 1)
				if err := repo.Delete(ctx, first.ID); err != nil {
					t.Fatal(err)
				}
			case "delete middle":
				middle := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Middle"), 3)
				createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Last"), 4)
				if err := repo.Delete(ctx, middle.ID); err != nil {
					t.Fatal(err)
				}
				wantVersion = 1
			}
			entries, state, err := repo.ListDashboard(ctx)
			if err != nil || state.Capacity(1) != wantCapacity || state.Capacity(2) != 9 || state.Version != wantVersion {
				t.Fatalf("dashboard state %+v, err=%v; want capacity=%d version=%d", state, err, wantCapacity, wantVersion)
			}
			if operation == "delete first" || operation == "move first" {
				if len(entries) != 9 {
					t.Fatalf("compacted first group contains %d movies, want 9", len(entries))
				}
				for _, entry := range entries {
					if entry.GroupNumber != 1 {
						t.Fatalf("group %d was not compacted to 1", entry.GroupNumber)
					}
				}
			}
			if operation == "delete only group" {
				createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "New collection"), 1)
				state, err = repo.GroupState(ctx)
				if err != nil || state.Capacity(1) != 9 {
					t.Fatalf("new collection restored historical capacity: %+v, %v", state, err)
				}
			}
		})
	}
}

// Build the pre-015 schema with legal legacy gaps, then apply the actual Up
// migration. A later compaction must not give a normal group the historical
// eight-pick capacity just because its display number becomes 1.
func TestEntryGroupStateLegacyUpgradePostgres(t *testing.T) {
	migration, err := os.ReadFile("../../migrations/015_add_entry_group_state.sql")
	if err != nil {
		t.Fatal(err)
	}
	sections := strings.SplitN(string(migration), "-- +goose Down", 2)
	for _, tc := range []struct {
		name                       string
		firstGroup, size, capacity int
	}{
		{"historical group already absent", 2, 9, 9},
		{"historical group remains", 1, 8, 8},
		{"fresh database", 0, 0, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := ratingTestPool(t)
			ctx := context.Background()
			// 015 only adds this state table; its Down leaves the pre-upgrade schema.
			if _, err := pool.Exec(ctx, sections[1]); err != nil {
				t.Fatal(err)
			}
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
			if _, err := pool.Exec(ctx, sections[0]); err != nil {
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
