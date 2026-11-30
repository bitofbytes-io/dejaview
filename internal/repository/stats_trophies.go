package repository

import (
	"context"
	"fmt"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

// GetAdvantageHolder returns the person who picked last in the group before
// the current (highest) one, and that group's number. The previous group is
// the highest group below the current one that has entries, so an emptied
// group number is skipped. Before a second group exists it returns nil and 0;
// a previous group with no picker for its last entry returns nil and the
// group number.
func (r *StatsRepository) GetAdvantageHolder(ctx context.Context) (*model.Person, int, error) {
	query := `
		WITH previous AS (
			SELECT MAX(group_number) AS group_number
			FROM entries
			WHERE group_number < (SELECT MAX(group_number) FROM entries)
		)
		SELECT previous.group_number, p.id, p.initial, p.name, p.color
		FROM previous
		LEFT JOIN LATERAL (
			SELECT e.picked_by_person_id
			FROM entries e
			WHERE e.group_number = previous.group_number
			ORDER BY e.position DESC
			LIMIT 1
		) last_pick ON true
		LEFT JOIN persons p ON p.id = last_pick.picked_by_person_id`

	var prevGroup *int
	var personID *uuid.UUID
	var initial, name, color *string
	if err := r.pool.QueryRow(ctx, query).Scan(&prevGroup, &personID, &initial, &name, &color); err != nil {
		return nil, 0, fmt.Errorf("get advantage holder: %w", err)
	}
	if prevGroup == nil || *prevGroup < 1 {
		return nil, 0, nil
	}
	if personID == nil || initial == nil || name == nil || color == nil {
		return nil, *prevGroup, nil
	}
	return &model.Person{ID: *personID, Initial: *initial, Name: *name, Color: *color}, *prevGroup, nil
}

// GetTrophyStats returns the three straightforward metrics used by the Trophy Room.
func (r *StatsRepository) GetTrophyStats(ctx context.Context) ([]model.TrophyStats, error) {
	query := `
		WITH entry_scores AS (
			SELECT entry_id, AVG(score) AS average_rating,
				SUM(score) AS total_score, COUNT(*) AS raters
			FROM ratings
			GROUP BY entry_id
			` + fullyRated + `
		),
		ratings_given AS (
			SELECT r.person_id, AVG(r.score) AS average, COUNT(*) AS rating_count
			FROM ratings r
			JOIN entry_scores es ON es.entry_id = r.entry_id
			GROUP BY r.person_id
		),
		-- Average each pick's family score, so a pick rated by three people
		-- weighs the same as one rated by four.
		ratings_received AS (
			SELECT e.picked_by_person_id AS person_id,
				AVG(es.average_rating) AS average,
				COUNT(*) AS pick_count
			FROM entries e
			JOIN entry_scores es ON es.entry_id = e.id
			WHERE e.picked_by_person_id IS NOT NULL
			GROUP BY e.picked_by_person_id
		),
		picked_runtime AS (
			SELECT e.picked_by_person_id AS person_id,
				COALESCE(SUM(m.runtime_minutes), 0) AS total_runtime,
				COUNT(m.runtime_minutes) AS runtime_pick_count
			FROM entries e
			JOIN movies m ON m.id = e.movie_id
			WHERE e.picked_by_person_id IS NOT NULL
			GROUP BY e.picked_by_person_id
		),
		-- How far each score sits from the average of everyone else's
		-- scores on the same movie.
		rating_gaps AS (
			SELECT r.person_id,
				AVG(ABS(r.score - (es.total_score - r.score) / (es.raters - 1))) AS average,
				COUNT(*) AS rating_count
			FROM ratings r
			JOIN entry_scores es ON es.entry_id = r.entry_id
			WHERE es.raters > 1
			GROUP BY r.person_id
		)
		SELECT p.id, p.initial, p.name, p.color,
			COALESCE(rg.average, 0), COALESCE(rg.rating_count, 0),
			COALESCE(rr.average, 0), COALESCE(rr.pick_count, 0),
			COALESCE(pr.total_runtime, 0), COALESCE(pr.runtime_pick_count, 0),
			COALESCE(gap.average, 0), COALESCE(gap.rating_count, 0)
		FROM persons p
		LEFT JOIN ratings_given rg ON rg.person_id = p.id
		LEFT JOIN ratings_received rr ON rr.person_id = p.id
		LEFT JOIN picked_runtime pr ON pr.person_id = p.id
		LEFT JOIN rating_gaps gap ON gap.person_id = p.id
		ORDER BY p.name`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get trophy stats: %w", err)
	}
	defer rows.Close()

	var stats []model.TrophyStats
	for rows.Next() {
		person := &model.Person{}
		var stat model.TrophyStats
		if err := rows.Scan(
			&person.ID,
			&person.Initial,
			&person.Name,
			&person.Color,
			&stat.AvgRatingGiven,
			&stat.RatingsGiven,
			&stat.AvgRatingReceived,
			&stat.FullyRatedPicks,
			&stat.TotalRuntimePicked,
			&stat.PicksWithKnownRuntime,
			&stat.AvgRatingGap,
			&stat.GapRatings,
		); err != nil {
			return nil, fmt.Errorf("scan trophy stats: %w", err)
		}
		stat.Person = person
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}
