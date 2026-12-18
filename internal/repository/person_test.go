package repository

import (
	"errors"
	"testing"

	"github.com/drywaters/dejaview/test-support/testdb"
	"github.com/google/uuid"
)

func TestPersonRepositoryManagesPeople(t *testing.T) {
	ctx, pool := testdb.Open(t)
	repo := NewPersonRepository(pool)

	created, err := repo.Create(ctx, "Z", "Zed", "mint")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == uuid.Nil || created.Initial != "Z" || created.Name != "Zed" || created.Color != "mint" {
		t.Fatalf("unexpected person %+v", created)
	}
	if _, err := repo.Create(ctx, "Z", "Other", "rose"); !errors.Is(err, ErrPersonInitialTaken) {
		t.Fatalf("duplicate initial: got %v, want ErrPersonInitialTaken", err)
	}

	saved, err := repo.Update(ctx, created.ID, "Zedd", "amber")
	if err != nil || saved.ID != created.ID || saved.Name != "Zedd" || saved.Initial != "Z" || saved.Color != "amber" {
		t.Fatalf("saved person %+v, err %v", saved, err)
	}
	if got, err := repo.GetByID(ctx, created.ID); err != nil || *got != *saved {
		t.Fatalf("persisted person %+v, err %v", got, err)
	}
	people, err := repo.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, person := range people {
		if person.ID == created.ID {
			found = true
			if person.Name != "Zedd" || person.Color != "amber" || person.Initial != "Z" {
				t.Fatalf("update not stored: %+v", person)
			}
		}
	}
	if !found {
		t.Fatal("created person missing from GetAll")
	}
	if _, err := repo.Update(ctx, uuid.New(), "Nobody", "rose"); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("update unknown: got %v, want ErrPersonNotFound", err)
	}

	if err := repo.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete unused person: %v", err)
	}
	if err := repo.Delete(ctx, created.ID); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("delete twice: got %v, want ErrPersonNotFound", err)
	}
}

func TestPersonRepositoryKeepsPeopleWithRatingsOrPicks(t *testing.T) {
	ctx, pool := testdb.Open(t)
	repo := NewPersonRepository(pool)

	rater, err := repo.Create(ctx, "R", "Rater", "rose")
	if err != nil {
		t.Fatal(err)
	}
	picker, err := repo.Create(ctx, "P", "Picker", "mint")
	if err != nil {
		t.Fatal(err)
	}
	movieID := insertTestMovie(t, ctx, pool, "Kept")
	entry := createTestEntry(t, ctx, NewEntryRepository(pool), movieID, 1)
	if _, err := pool.Exec(ctx, `INSERT INTO ratings (person_id, entry_id, score) VALUES ($1, $2, 7)`, rater.ID, entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE entries SET picked_by_person_id = $1 WHERE id = $2`, picker.ID, entry.ID); err != nil {
		t.Fatal(err)
	}

	for _, person := range []uuid.UUID{rater.ID, picker.ID} {
		if err := repo.Delete(ctx, person); !errors.Is(err, ErrPersonInUse) {
			t.Fatalf("delete %s: got %v, want ErrPersonInUse", person, err)
		}
	}

	var pickedBy *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT picked_by_person_id FROM entries WHERE id = $1`, entry.ID).Scan(&pickedBy); err != nil {
		t.Fatal(err)
	}
	if pickedBy == nil || *pickedBy != picker.ID {
		t.Fatalf("pick was cleared: %v", pickedBy)
	}
}
