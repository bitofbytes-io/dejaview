package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

func TestEntryCompactsGroupsPostgres(t *testing.T) {
	for _, operation := range []string{"delete middle", "delete last", "move forward", "move backward", "rollback"} {
		t.Run(operation, func(t *testing.T) {
			pool := ratingTestPool(t)
			ctx := context.Background()
			repo := NewEntryRepository(pool)
			shared := insertTestMovie(t, ctx, pool, "Repeated movie")
			first := createTestEntry(t, ctx, repo, shared, 1)
			middle := createTestEntry(t, ctx, repo, insertTestMovie(t, ctx, pool, "Middle"), 2)
			last := createTestEntry(t, ctx, repo, shared, 3)
			fourth := createTestEntry(t, ctx, repo, shared, 4)
			var picker uuid.UUID
			if err := pool.QueryRow(ctx, "SELECT id FROM persons LIMIT 1").Scan(&picker); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, "UPDATE entries SET picked_by_person_id=$1 WHERE id=$2", picker, last.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, "INSERT INTO ratings(person_id,entry_id,score) VALUES($1,$2,8)", picker, last.ID); err != nil {
				t.Fatal(err)
			}
			want := map[uuid.UUID][2]int{first.ID: {1, 1}, middle.ID: {2, 1}, last.ID: {3, 1}, fourth.ID: {4, 1}}
			switch operation {
			case "delete middle":
				if err := repo.Delete(ctx, middle.ID); err != nil {
					t.Fatal(err)
				}
				delete(want, middle.ID)
				want[last.ID] = [2]int{2, 1}
				want[fourth.ID] = [2]int{3, 1}
			case "delete last":
				if err := repo.Delete(ctx, fourth.ID); err != nil {
					t.Fatal(err)
				}
				delete(want, fourth.ID)
			case "move forward", "move backward", "rollback":
				target := 4
				if operation == "move backward" {
					target = 1
				}
				input := model.UpdateEntryInput{GroupNumber: &target}
				if operation == "rollback" {
					unknown := uuid.New()
					input.PickedByPersonID = &unknown
				}
				err := repo.Update(ctx, middle.ID, input)
				if operation == "rollback" {
					if !errors.Is(err, ErrPersonNotFound) {
						t.Fatal(err)
					}
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				want[last.ID] = [2]int{2, 1}
				want[fourth.ID] = [2]int{3, 1}
				want[middle.ID] = [2]int{3, 2}
				if operation == "move backward" {
					want[middle.ID] = [2]int{1, 2}
				}
			}
			for id, expected := range want {
				group, pos := entryGroupAndPosition(t, ctx, pool, id)
				if [2]int{group, pos} != expected {
					t.Fatalf("%s at %d/%d, want %v", id, group, pos, expected)
				}
			}
			got, err := repo.GetByID(ctx, last.ID)
			if err != nil || got.PickedByPersonID == nil || *got.PickedByPersonID != picker || len(got.Ratings) != 1 || got.Ratings[0].Score != 8 {
				t.Fatalf("lost references: %+v, %v", got, err)
			}
			if _, err := pool.Exec(ctx, "DELETE FROM ratings WHERE person_id=$1", picker); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, "DELETE FROM persons WHERE id=$1", picker); err != nil {
				t.Fatal(err)
			}
			got, err = repo.GetByID(ctx, last.ID)
			if err != nil || got.PickedByPersonID != nil {
				t.Fatalf("picker SET NULL lost: %+v %v", got, err)
			}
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
			pool := ratingTestPool(t)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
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
