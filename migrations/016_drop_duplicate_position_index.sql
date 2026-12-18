-- +goose Up
-- Migration 010 backs the same column order with a unique constraint.
DROP INDEX idx_entries_group_position;

-- +goose Down
CREATE INDEX idx_entries_group_position ON entries(group_number, position);
