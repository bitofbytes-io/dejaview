package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/test-support/testdb"
	"github.com/google/uuid"
)

func TestEntryCompactsGroupsPostgres(t *testing.T) {
	// Positions are listed in original entry order. Zero means deleted.
	type positions [4][2]int
	check := func(t *testing.T, f groupFixture, ids [4]uuid.UUID, picker uuid.UUID, want positions) {
		t.Helper()
		for i, id := range ids {
			if want[i] == [2]int{} {
				if entry, err := f.repo.GetByID(f.ctx, id); err != nil || entry != nil {
					t.Fatalf("expected deletion of %s, got %+v, %v", id, entry, err)
				}
				continue
			}
			group, pos := entryGroupAndPosition(t, f.ctx, f.pool, id)
			if [2]int{group, pos} != want[i] {
				t.Fatalf("%s at %d/%d, want %v", id, group, pos, want[i])
			}
		}
		got, err := f.repo.GetByID(f.ctx, ids[2])
		if err != nil || got == nil || got.PickedByPersonID == nil || *got.PickedByPersonID != picker || len(got.Ratings) != 1 || got.Ratings[0].Score != 8 {
			t.Fatalf("lost references: %+v, %v", got, err)
		}
	}
	seed := func(t *testing.T) (groupFixture, [4]uuid.UUID, uuid.UUID) {
		t.Helper()
		f := newGroupFixture(t)
		people := testPeople(t, f.ctx, f.pool)
		picker := people["A"]
		shared := insertTestMovie(t, f.ctx, f.pool, "Repeated movie")
		first := createTestEntry(t, f.ctx, f.repo, shared, 1)
		middle := f.add(2)
		third := createTestEntryWithPicker(t, f.ctx, f.repo, shared, 3, &picker)
		fourth := createTestEntry(t, f.ctx, f.repo, shared, 4)
		testRater(t, f.ctx, f.pool, people)(third.ID, map[string]float64{"A": 8})
		return f, [4]uuid.UUID{first.ID, middle, third.ID, fourth.ID}, picker
	}
	t.Run("delete middle", func(t *testing.T) {
		f, ids, picker := seed(t)
		f.remove(ids[1])
		check(t, f, ids, picker, positions{{1, 1}, {}, {2, 1}, {3, 1}})
		// Verify ON DELETE SET NULL once after an actual compaction.
		if _, err := f.pool.Exec(f.ctx, "DELETE FROM ratings WHERE person_id=$1", picker); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(f.ctx, "DELETE FROM persons WHERE id=$1", picker); err != nil {
			t.Fatal(err)
		}
		if got, err := f.repo.GetByID(f.ctx, ids[2]); err != nil || got == nil || got.PickedByPersonID != nil {
			t.Fatalf("picker SET NULL lost: %+v %v", got, err)
		}
	})
	t.Run("delete last", func(t *testing.T) {
		f, ids, picker := seed(t)
		f.remove(ids[3])
		check(t, f, ids, picker, positions{{1, 1}, {2, 1}, {3, 1}, {}})
	})
	for _, tc := range []struct {
		name    string
		input   model.UpdateEntryInput
		wantErr error
		want    positions
	}{
		{"move forward", model.UpdateEntryInput{GroupNumber: new(4)}, nil, positions{{1, 1}, {3, 2}, {2, 1}, {3, 1}}},
		{"move backward", model.UpdateEntryInput{GroupNumber: new(1)}, nil, positions{{1, 1}, {1, 2}, {2, 1}, {3, 1}}},
		{"rollback", model.UpdateEntryInput{GroupNumber: new(4), PickedByPersonID: new(uuid.New())}, ErrPersonNotFound, positions{{1, 1}, {2, 1}, {3, 1}, {4, 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, ids, picker := seed(t)
			if err := f.repo.Update(f.ctx, ids[1], tc.input); !errors.Is(err, tc.wantErr) {
				t.Fatalf("move: %v, want %v", err, tc.wantErr)
			}
			check(t, f, ids, picker, tc.want)
		})
	}
}

// Removing group 2 leaves group 3 in range but changes which entries it
// contains. Writers must wait for commit or rollback before using the target.
func TestEntryCompactionSerializesWritersPostgres(t *testing.T) {
	for _, tc := range []struct {
		operation string
		target    int
		commit    bool
		wantErr   error
	}{
		{"create", 3, true, ErrGroupNumberingChanged},
		{"create", 5, true, ErrGroupNumberingChanged},
		{"move", 3, true, ErrGroupNumberingChanged},
		{"move from renumbered group", 1, true, ErrGroupNumberingChanged},
		{"reorder", 3, true, ErrReorderMismatch},
		{"delete", 0, true, nil},
		{"create", 3, false, nil},
		{"move", 3, false, nil},
		{"reorder", 3, false, nil},
	} {
		t.Run(fmt.Sprintf("%s/target=%d/commit=%v", tc.operation, tc.target, tc.commit), func(t *testing.T) {
			ctx, pool := testdb.Open(t)
			repo := NewEntryRepository(pool)
			resident := func(group int) *model.Entry {
				return createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Resident"), group)
			}
			resident(1) // Keep the mover's source group alive.
			mover := resident(1)
			middle := resident(2)
			third, peer := resident(3), resident(3)
			fourth := resident(4)
			movie := insertTestMovie(t, ctx, pool, "New")

			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			if err := lockEntryGroups(ctx, tx); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "DELETE FROM entries WHERE id=$1", middle.ID); err != nil {
				t.Fatal(err)
			}
			if err := compactEntryGroups(ctx, tx, 2); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() {
				switch tc.operation {
				case "create":
					_, err := repo.Create(ctx, model.CreateEntryInput{MovieID: movie, GroupNumber: tc.target})
					done <- err
				case "move":
					done <- repo.Update(ctx, mover.ID, model.UpdateEntryInput{GroupNumber: &tc.target})
				case "move from renumbered group":
					done <- repo.Update(ctx, fourth.ID, model.UpdateEntryInput{GroupNumber: &tc.target})
				case "reorder":
					// The first ID gets the highest position, swapping the two residents.
					done <- repo.ReorderEntries(ctx, tc.target, []uuid.UUID{third.ID, peer.ID})
				case "delete":
					done <- repo.Delete(ctx, fourth.ID)
				}
			}()
			waitForBlockedWriter(t, ctx, pool, done)
			if tc.commit {
				err = tx.Commit(ctx)
			} else {
				err = tx.Rollback(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, tc.wantErr) {
				t.Fatalf("writer returned %v, want %v", err, tc.wantErr)
			}
			var maxGroup, groups int
			if err := pool.QueryRow(ctx, "SELECT MAX(group_number), COUNT(DISTINCT group_number) FROM entries").Scan(&maxGroup, &groups); err != nil {
				t.Fatal(err)
			}
			if maxGroup != groups {
				t.Fatalf("groups have gap: max=%d count=%d", maxGroup, groups)
			}
			assertPosition := func(id uuid.UUID, wantGroup, wantPos int) {
				t.Helper()
				if group, pos := entryGroupAndPosition(t, ctx, pool, id); group != wantGroup || pos != wantPos {
					t.Fatalf("%s at %d/%d, want %d/%d", id, group, pos, wantGroup, wantPos)
				}
			}
			if tc.wantErr != nil {
				assertPosition(mover.ID, 1, 2)
				assertPosition(fourth.ID, 3, 1)
				var count int
				if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM entries WHERE movie_id=$1", movie).Scan(&count); err != nil || count != 0 {
					t.Fatalf("rejected add persisted: count=%d err=%v", count, err)
				}
				return
			}
			switch tc.operation {
			case "create":
				var id uuid.UUID
				if err := pool.QueryRow(ctx, "SELECT id FROM entries WHERE movie_id=$1", movie).Scan(&id); err != nil {
					t.Fatalf("read created entry: %v", err)
				}
				assertPosition(id, tc.target, 3)
			case "move":
				assertPosition(mover.ID, tc.target, 3)
			case "reorder":
				assertPosition(third.ID, tc.target, 2)
				assertPosition(peer.ID, tc.target, 1)
			case "delete":
				if got, err := repo.GetByID(ctx, fourth.ID); err != nil || got != nil {
					t.Fatalf("deleted entry still readable: %+v, err=%v", got, err)
				}
			}
		})
	}
}
