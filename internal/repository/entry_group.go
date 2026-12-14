package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CheckGroup returns ErrInvalidGroup unless group is an existing group or
// the next new one. Create checks again under the global group lock; this lets a
// caller reject a stale group before writing anything else.
func (r *EntryRepository) CheckGroup(ctx context.Context, group int) error {
	return checkGroup(ctx, r.pool, group, nil)
}

func checkGroup(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, group int, excludeID *uuid.UUID) error {
	var maxGroup int
	var exists bool
	if err := db.QueryRow(ctx, `
		SELECT COALESCE(MAX(group_number), 0),
		       EXISTS (SELECT 1 FROM entries WHERE group_number = $1::bigint)
		FROM entries WHERE id IS DISTINCT FROM $2`, group, excludeID,
	).Scan(&maxGroup, &exists); err != nil {
		return fmt.Errorf("read groups: %w", err)
	}
	if group < 1 || (!exists && group != maxGroup+1) {
		return ErrInvalidGroup
	}
	return nil
}

// GroupState reads the current numeric-selection generation without taking the
// write lock, so callers can capture it before waiting on locks or remote APIs.
func (r *EntryRepository) GroupState(ctx context.Context) (model.EntryGroupState, error) {
	return readGroupState(ctx, r.pool)
}

func readGroupState(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (model.EntryGroupState, error) {
	var state model.EntryGroupState
	err := db.QueryRow(ctx, "SELECT version, first_group_capacity FROM entry_group_state WHERE singleton").Scan(&state.Version, &state.FirstGroupCapacity)
	if err != nil {
		return state, fmt.Errorf("read entry group state: %w", err)
	}
	return state, nil
}

func (r *EntryRepository) groupVersion(ctx context.Context, supplied *int64) (int64, error) {
	if supplied != nil {
		return *supplied, nil
	}
	state, err := r.GroupState(ctx)
	return state.Version, err
}

func checkGroupVersion(ctx context.Context, tx pgx.Tx, expected int64) error {
	state, err := readGroupState(ctx, tx)
	if err != nil {
		return err
	}
	if state.Version != expected {
		return ErrGroupNumberingChanged
	}
	return nil
}

// moveEntryToGroup requires lockEntryGroups. It appends the entry to the
// target group, then compacts groups if the source became empty.
func moveEntryToGroup(ctx context.Context, tx pgx.Tx, id uuid.UUID, targetGroup int) error {
	var sourceGroup int
	var movieID uuid.UUID
	err := tx.QueryRow(ctx, "SELECT group_number, movie_id FROM entries WHERE id = $1 FOR UPDATE", id).Scan(&sourceGroup, &movieID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrEntryNotFound
	}
	if err != nil {
		return fmt.Errorf("move entry read group: %w", err)
	}

	if sourceGroup == targetGroup {
		return nil
	}

	// Exclude the mover when advancing so a lone last entry cannot skip ahead.
	// Moving back must not turn a legacy gap into the next new group.
	var excludeID *uuid.UUID
	if targetGroup > sourceGroup {
		excludeID = &id
	}
	if err := checkGroup(ctx, tx, targetGroup, excludeID); err != nil {
		return err
	}

	var exists bool
	if err := tx.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM entries WHERE movie_id = $1 AND group_number = $2)",
		movieID, targetGroup,
	).Scan(&exists); err != nil {
		return fmt.Errorf("move entry check duplicate: %w", err)
	}
	if exists {
		return ErrEntryExistsInGroup
	}

	if _, err := tx.Exec(ctx, `
		UPDATE entries
		SET group_number = $2,
		    position = COALESCE((SELECT MAX(position) FROM entries WHERE group_number = $2), 0) + 1
		WHERE id = $1`,
		id, targetGroup,
	); err != nil {
		return fmt.Errorf("move entry: %w", err)
	}
	return compactEntryGroups(ctx, tx, sourceGroup)
}

// lockEntryGroups serializes all entry mutations on (1, 0) because compaction
// can renumber other groups. Each writer takes it once before validating group
// versions, reading groups or positions, or locking entry rows.
func lockEntryGroups(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1, 0)"); err != nil {
		return fmt.Errorf("lock entry groups: %w", err)
	}
	return nil
}

// compactEntryGroups requires lockEntryGroups. Move groups in ascending order
// into empty numbers: a single dense-rank UPDATE can violate the immediate
// movie/group and group/position unique constraints before other rows move.
// Only group numbers change; entry IDs, positions, ratings, and pickers survive.
func compactEntryGroups(ctx context.Context, tx pgx.Tx, sourceGroup int) error {
	var remains bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM entries WHERE group_number=$1)", sourceGroup).Scan(&remains); err != nil {
		return fmt.Errorf("check emptied entry group: %w", err)
	}
	if remains {
		return nil
	}
	// Advance even when the last group disappears: its old number can be
	// reused as the next new group, but it no longer identifies the same group.
	if _, err := tx.Exec(ctx, `UPDATE entry_group_state SET version=version+1,
		first_group_capacity=CASE WHEN $1=1 THEN 9 ELSE first_group_capacity END WHERE singleton`, sourceGroup); err != nil {
		return fmt.Errorf("advance entry group state: %w", err)
	}
	rows, err := tx.Query(ctx, "SELECT DISTINCT group_number FROM entries ORDER BY group_number")
	if err != nil {
		return fmt.Errorf("read groups to compact: %w", err)
	}
	groups, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return fmt.Errorf("scan groups to compact: %w", err)
	}
	for i, group := range groups {
		if group == i+1 {
			continue
		}
		if _, err := tx.Exec(ctx, "UPDATE entries SET group_number = $1 WHERE group_number = $2", i+1, group); err != nil {
			return fmt.Errorf("compact entry group: %w", err)
		}
	}
	return nil
}
