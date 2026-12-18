package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrPersonInitialTaken is returned when another person already has the initial.
	ErrPersonInitialTaken = errors.New("person initial already in use")
	// ErrPersonInUse is returned when a person with ratings or picks is deleted.
	ErrPersonInUse = errors.New("person has ratings or picks")
)

// PersonRepository handles database operations for persons
type PersonRepository struct {
	pool *pgxpool.Pool
}

// NewPersonRepository creates a new PersonRepository
func NewPersonRepository(pool *pgxpool.Pool) *PersonRepository {
	return &PersonRepository{pool: pool}
}

// GetAll retrieves all persons ordered by initial
func (r *PersonRepository) GetAll(ctx context.Context) ([]*model.Person, error) {
	query := `SELECT id, initial, name, color FROM persons ORDER BY initial`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get all persons: %w", err)
	}
	defer rows.Close()

	var persons []*model.Person
	for rows.Next() {
		person, err := scanPerson(rows)
		if err != nil {
			return nil, err
		}
		persons = append(persons, person)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate persons: %w", err)
	}

	return persons, nil
}

// Create adds a person. It returns ErrPersonInitialTaken when another person
// already has the initial.
func (r *PersonRepository) Create(ctx context.Context, initial, name, color string) (*model.Person, error) {
	person := &model.Person{}
	err := r.pool.QueryRow(ctx,
		`INSERT INTO persons (initial, name, color) VALUES ($1, $2, $3)
		RETURNING id, initial, name, color`,
		initial, name, color,
	).Scan(&person.ID, &person.Initial, &person.Name, &person.Color)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return nil, ErrPersonInitialTaken
	}
	if err != nil {
		return nil, fmt.Errorf("create person: %w", err)
	}
	return person, nil
}

// GetByID loads one existing card, including the immutable initial.
func (r *PersonRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.Person, error) {
	return scanPerson(r.pool.QueryRow(ctx, `SELECT id, initial, name, color FROM persons WHERE id = $1`, id))
}

// Update returns the saved card in the same statement as the write.
func (r *PersonRepository) Update(ctx context.Context, id uuid.UUID, name, color string) (*model.Person, error) {
	return scanPerson(r.pool.QueryRow(ctx, `UPDATE persons SET name = $2, color = $3 WHERE id = $1
		RETURNING id, initial, name, color`, id, name, color))
}

func scanPerson(row pgx.Row) (*model.Person, error) {
	var person model.Person
	err := row.Scan(&person.ID, &person.Initial, &person.Name, &person.Color)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrPersonNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read person: %w", err)
	}
	return &person, nil
}

// nullablePerson holds the nullable columns from a LEFT JOIN on persons.
type nullablePerson struct {
	id                   *uuid.UUID
	initial, name, color *string
}

func (p nullablePerson) person() *model.Person {
	if p.id == nil || p.initial == nil || p.name == nil || p.color == nil {
		return nil
	}
	return &model.Person{ID: *p.id, Initial: *p.initial, Name: *p.name, Color: *p.color}
}

// Delete removes a person who has no ratings and has not picked a movie, so
// it never erases scores or clears who picked an entry. It returns
// ErrPersonInUse for anyone else and ErrPersonNotFound for an unknown ID.
func (r *PersonRepository) Delete(ctx context.Context, id uuid.UUID) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("delete person begin tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	// FOR UPDATE conflicts with the key-share lock that a rating or pick takes
	// on this row to check its foreign key. A concurrent write therefore either
	// committed before this point and shows in the check below, or waits for
	// the commit and then fails its foreign key.
	var locked uuid.UUID
	err = tx.QueryRow(ctx, `SELECT id FROM persons WHERE id = $1 FOR UPDATE`, id).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPersonNotFound
	}
	if err != nil {
		return fmt.Errorf("delete person lock: %w", err)
	}

	var inUse bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM ratings WHERE person_id = $1)
		    OR EXISTS (SELECT 1 FROM entries WHERE picked_by_person_id = $1)`, id).Scan(&inUse); err != nil {
		return fmt.Errorf("delete person check use: %w", err)
	}
	if inUse {
		return ErrPersonInUse
	}

	if _, err := tx.Exec(ctx, `DELETE FROM persons WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete person: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("delete person commit: %w", err)
	}
	return nil
}
