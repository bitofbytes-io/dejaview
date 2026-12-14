package pages

import (
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

func TestStatsPageRendersFriendlyEmptyState(t *testing.T) {
	html := render(t, StatsPage(&model.StatsData{}, false))

	assertContains(t, html, "Family Trophy Room", "The show starts soon!", `href="/"`, "Find Our First Movie")
}

func TestStatsPageRendersTrophiesAndRankedMovies(t *testing.T) {
	winner := &model.Person{ID: uuid.New(), Initial: "D", Name: "Daniel", Color: "mint"}
	entry := &model.Entry{
		ID:             uuid.New(),
		GroupNumber:    2,
		Movie:          &model.Movie{ID: uuid.New(), Title: "The Family Favorite"},
		PickedByPerson: winner,
	}
	data := &model.StatsData{
		AdvantageHolder: winner,
		AdvantageGroup:  1,
		Trophies: []model.Trophy{{
			Title: "Crowd Pleaser", Description: "Big cheers", Icon: "popcorn",
			Winners: []*model.Person{winner}, Value: "9.2 family average",
		}},
		TopMovies: []model.RankedMovie{{Entry: entry, AverageRating: 9.2}},
		Genres: model.GenreSpotlight{
			PickerGenres:   []model.PickerGenre{{Person: winner, Genre: "Science Fiction", Picks: 3, TaggedPicks: 4}},
			FamilyFavorite: &model.GenreRating{Genre: "Comedy", AverageRating: 8.5, Movies: 2},
			Loyalist: model.Trophy{
				Title: "Genre Loyalist", Description: "Sticks with it", Icon: "film-reel",
				Winners: []*model.Person{winner}, Value: "75% of picks in one genre",
			},
		},
		TotalMoviesWatched:    1,
		TotalWatchTimeMinutes: 10040,
		FullyRatedMovies:      1,
	}

	html := render(t, StatsPage(data, false))
	assertContains(t, html,
		"Next Movie Night Bonus",
		"Family High Fives",
		"Crowd Pleaser",
		"Genre Spotlight",
		"Genre Loyalist",
		"75% of picks in one genre",
		"Family Favorite Genre",
		"Comedy",
		"8.5 family average over 2 movies",
		"Daniel: Science Fiction (3)",
		"Family Top Five",
		"The Family Favorite",
		"9.2",
		"/movies/"+entry.ID.String(),
		"167h 20m",
		`aria-label="Family movie night totals"`,
		"Movies Watched", "Movie Time Together", "Family-Rated Movies",
		`aria-label="Rank 1"`,
		`Picked by</span><span class="trophy-winner person-mint"`,
	)
}

func TestStatsPageRendersTasteMatch(t *testing.T) {
	aiden := &model.Person{ID: uuid.New(), Initial: "A", Name: "Aiden", Color: "violet"}
	caleb := &model.Person{ID: uuid.New(), Initial: "C", Name: "Caleb", Color: "amber"}
	daniel := &model.Person{ID: uuid.New(), Initial: "D", Name: "Daniel", Color: "cyan"}
	correlation := -0.25
	divisive := &model.DivisiveMovie{EntryID: uuid.New(), Title: "Cube", LowScore: 2, HighScore: 9.5}
	data := &model.StatsData{
		TotalMoviesWatched: 3,
		TasteMatch: model.TasteMatch{
			Columns: []*model.Person{aiden, caleb},
			Rows: []model.TasteRow{
				{Person: caleb, Cells: []*model.TastePair{{SharedMovies: 1, AvgGap: 0.5}}},
				{Person: daniel, Cells: []*model.TastePair{nil, {SharedMovies: 6, AvgGap: 2.5, Correlation: &correlation}}},
			},
			MostDivisive: divisive,
			Contrarian: model.Trophy{
				Title: "Contrarian", Icon: "chart-up",
				Winners: []*model.Person{daniel}, Value: "2.1 points from the family, on average",
			},
		},
	}

	html := render(t, StatsPage(data, false))
	assertContains(t, html,
		"Taste Match",
		"Who Rates Alike",
		"Rating agreement between each pair of people",
		`scope="col"`, `scope="row"`, `class="sr-only">Aiden</span>`, `class="sr-only">Daniel</span>`,
		`title="1 shared movie, 0.5 points apart on average"`, "±0.5",
		"No shared movies yet",
		`title="6 shared movies, 2.5 points apart on average"`, "−0.25",
		"Most Divisive Movie",
		`href="/movies/`+divisive.EntryID.String()+`"`,
		">Cube</a>",
		"Scores from 2.0 to 9.5",
		"Contrarian",
		"2.1 points from the family, on average",
	)
}

func TestStatsPageWaitsForRatings(t *testing.T) {
	html := render(t, StatsPage(&model.StatsData{TotalMoviesWatched: 1}, false))
	assertContains(t, html, "Needs two people", "Waiting for a family-rated split", "Our chart is warming up", "No ratings yet")
	assertOmits(t, html, `class="taste-matrix`, `class="distribution-list"`)
}

func TestStatsPageRendersDecades(t *testing.T) {
	html := render(t, StatsPage(&model.StatsData{
		TotalMoviesWatched: 7,
		Decades: model.DecadeBreakdown{
			Decades: []model.DecadeStat{
				{Decade: 1980, Movies: 4, RatedMovies: 2, AverageRating: 8.3},
				{Decade: 1990, Movies: 1},
			},
			UnknownYear: 2,
		},
	}, false))
	assertContains(t, html,
		"Decades We Watch",
		`<span class="decade-label">1980s</span>`,
		`<progress class="decade-bar" max="4" value="4" aria-label="1980s, 4 movies">`,
		`<span class="decade-count">4 movies</span>`,
		">8.3</span>",
		`title="Family average over 2 family-rated movies"`,
		`<span class="decade-label">1990s</span>`,
		`<progress class="decade-bar" max="4" value="1" aria-label="1990s, 1 movie">`,
		`<span class="decade-count">1 movie</span>`,
		"No family-rated movies yet",
		"2 movies have no release year and are not counted above.",
	)

	html = render(t, StatsPage(&model.StatsData{TotalMoviesWatched: 1, Decades: model.DecadeBreakdown{UnknownYear: 1}}, false))
	assertContains(t, html, "No release years yet", "1 movie has no release year and is not counted above.")
	assertOmits(t, html, `class="decade-list"`)
}
