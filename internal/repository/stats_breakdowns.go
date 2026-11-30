package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

// GetGenrePickStats returns, for each picker and genre in the saved TMDB
// metadata, how many picks carry the genre and how the family rated them.
// Movies without genre metadata are skipped, and only family-rated entries
// (see fullyRated) count toward ratings.
func (r *StatsRepository) GetGenrePickStats(ctx context.Context) ([]model.GenrePickStat, error) {
	query := `
		WITH entry_scores AS (
			SELECT entry_id, AVG(score) AS average_rating
			FROM ratings
			GROUP BY entry_id
			` + fullyRated + `
		),
		entry_genres AS (
			SELECT e.id AS entry_id, e.picked_by_person_id AS person_id, g.genre, es.average_rating
			FROM entries e
			JOIN movies m ON m.id = e.movie_id
			CROSS JOIN LATERAL (
				SELECT DISTINCT BTRIM(elem.value ->> 'name') AS genre
				FROM jsonb_array_elements(
					CASE WHEN jsonb_typeof(m.metadata_json -> 'genres') = 'array'
						THEN m.metadata_json -> 'genres' ELSE '[]'::jsonb END
				) AS elem(value)
				WHERE jsonb_typeof(elem.value) = 'object'
					AND jsonb_typeof(elem.value -> 'name') = 'string'
					AND BTRIM(elem.value ->> 'name') <> ''
			) g
			LEFT JOIN entry_scores es ON es.entry_id = e.id
		),
		tagged AS (
			SELECT person_id, COUNT(DISTINCT entry_id) AS tagged_picks
			FROM entry_genres
			GROUP BY person_id
		)
		SELECT p.id, p.initial, p.name, p.color, eg.genre,
			COUNT(*), MAX(t.tagged_picks),
			COUNT(eg.average_rating), COALESCE(SUM(eg.average_rating), 0)
		FROM entry_genres eg
		JOIN tagged t ON t.person_id IS NOT DISTINCT FROM eg.person_id
		LEFT JOIN persons p ON p.id = eg.person_id
		GROUP BY p.id, p.initial, p.name, p.color, eg.genre
		ORDER BY p.name, eg.genre`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get genre pick stats: %w", err)
	}
	defer rows.Close()

	var stats []model.GenrePickStat
	for rows.Next() {
		var personID *uuid.UUID
		var initial, name, color *string
		var stat model.GenrePickStat
		if err := rows.Scan(
			&personID, &initial, &name, &color, &stat.Genre,
			&stat.Picks, &stat.TaggedPicks, &stat.RatedPicks, &stat.RatingTotal,
		); err != nil {
			return nil, fmt.Errorf("scan genre pick stat: %w", err)
		}
		if personID != nil && initial != nil && name != nil && color != nil {
			stat.Person = &model.Person{ID: *personID, Initial: *initial, Name: *name, Color: *color}
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// GetDecadeStats returns, for each decade of release year, how many watched
// movies came out in it and how the family rated them, oldest decade first,
// and how many watched movies have no release year. Every entry counts toward
// the movie total, and only family-rated entries (see fullyRated) count toward
// the average.
func (r *StatsRepository) GetDecadeStats(ctx context.Context) (model.DecadeBreakdown, error) {
	query := `
		WITH entry_scores AS (
			SELECT entry_id, AVG(score) AS average_rating
			FROM ratings
			GROUP BY entry_id
			` + fullyRated + `
		)
		SELECT CASE WHEN m.release_year <= 0 THEN NULL ELSE m.release_year / 10 * 10 END, COUNT(*),
			COUNT(es.average_rating), COALESCE(AVG(es.average_rating), 0)
		FROM entries e
		JOIN movies m ON m.id = e.movie_id
		LEFT JOIN entry_scores es ON es.entry_id = e.id
		GROUP BY 1
		ORDER BY 1`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return model.DecadeBreakdown{}, fmt.Errorf("get decade stats: %w", err)
	}
	defer rows.Close()

	var breakdown model.DecadeBreakdown
	for rows.Next() {
		var decade *int
		var stat model.DecadeStat
		if err := rows.Scan(&decade, &stat.Movies, &stat.RatedMovies, &stat.AverageRating); err != nil {
			return model.DecadeBreakdown{}, fmt.Errorf("scan decade stat: %w", err)
		}
		if decade == nil {
			breakdown.UnknownYear = stat.Movies
			continue
		}
		stat.Decade = *decade
		breakdown.Decades = append(breakdown.Decades, stat)
	}

	return breakdown, rows.Err()
}

// GetMonthlyPicks returns how many entries were added in each of the last
// model.MonthsOfPicks calendar months (UTC), ending with the month of now,
// oldest first, and who picked them. Months with no entries are included with
// no picks. Entries with no picker, whether none was set or the person was
// deleted, count as a pick with a nil Person, listed after the named pickers.
func (r *StatsRepository) GetMonthlyPicks(ctx context.Context, now time.Time) ([]model.MonthlyPicks, error) {
	now = now.UTC()
	current := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	first := current.AddDate(0, -(model.MonthsOfPicks - 1), 0)

	query := `
		SELECT date_trunc('month', e.added_at AT TIME ZONE 'UTC'),
			p.id, p.initial, p.name, p.color, COUNT(*)
		FROM entries e
		LEFT JOIN persons p ON p.id = e.picked_by_person_id
		WHERE e.added_at >= $1 AND e.added_at < $2
		GROUP BY 1, p.id
		ORDER BY 1, p.name NULLS LAST, p.id`

	rows, err := r.pool.Query(ctx, query, first, current.AddDate(0, 1, 0))
	if err != nil {
		return nil, fmt.Errorf("get monthly picks: %w", err)
	}
	defer rows.Close()

	months := make([]model.MonthlyPicks, model.MonthsOfPicks)
	byMonth := make(map[time.Time]*model.MonthlyPicks, model.MonthsOfPicks)
	for i := range months {
		months[i].Month = first.AddDate(0, i, 0)
		byMonth[months[i].Month] = &months[i]
	}
	for rows.Next() {
		var month time.Time
		var personID *uuid.UUID
		var initial, name, color *string
		var count int
		if err := rows.Scan(&month, &personID, &initial, &name, &color, &count); err != nil {
			return nil, fmt.Errorf("scan monthly picks: %w", err)
		}
		bucket, ok := byMonth[month.UTC()]
		if !ok {
			continue
		}
		pick := model.PickerCount{Count: count}
		if personID != nil && initial != nil && name != nil && color != nil {
			pick.Person = &model.Person{ID: *personID, Initial: *initial, Name: *name, Color: *color}
		}
		bucket.Picks = append(bucket.Picks, pick)
		bucket.Total += count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read monthly picks: %w", err)
	}
	return months, nil
}

// GetRatingDistributions returns, for each person who has rated at least one
// movie, a histogram of their scores rounded to whole points, the mean of
// their exact scores and how many scores they have given, ordered by name.
// Every rating counts, not only family-rated movies, since the picture is of
// how that person rates. People with no ratings are left out.
func (r *StatsRepository) GetRatingDistributions(ctx context.Context) ([]model.RatingDistribution, error) {
	query := `
		WITH given AS (
			SELECT person_id, COUNT(*) AS rating_count, AVG(score) AS mean
			FROM ratings
			GROUP BY person_id
		),
		buckets AS (
			SELECT person_id, ROUND(score)::int AS bucket, COUNT(*) AS rating_count
			FROM ratings
			GROUP BY person_id, ROUND(score)
		)
		SELECT p.id, p.initial, p.name, p.color, g.rating_count, g.mean, b.bucket, b.rating_count
		FROM given g
		JOIN persons p ON p.id = g.person_id
		JOIN buckets b ON b.person_id = g.person_id
		ORDER BY p.name, p.id, b.bucket`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get rating distributions: %w", err)
	}
	defer rows.Close()

	var distributions []model.RatingDistribution
	for rows.Next() {
		person := &model.Person{}
		var count, bucket, inBucket int
		var mean float64
		if err := rows.Scan(&person.ID, &person.Initial, &person.Name, &person.Color, &count, &mean, &bucket, &inBucket); err != nil {
			return nil, fmt.Errorf("scan rating distribution: %w", err)
		}
		if bucket < 0 || bucket >= model.RatingBuckets {
			return nil, fmt.Errorf("scan rating distribution: bucket %d out of range", bucket)
		}
		if n := len(distributions); n == 0 || distributions[n-1].Person.ID != person.ID {
			distributions = append(distributions, model.RatingDistribution{Person: person, Count: count, Mean: mean})
		}
		distributions[len(distributions)-1].Buckets[bucket] = inBucket
	}

	return distributions, rows.Err()
}
