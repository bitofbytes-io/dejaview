package pages

import (
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

func TestDashboardControls(t *testing.T) {
	entry, persons := ratedEntry()
	ana, ben := persons[0], persons[1]
	other := &model.Entry{
		ID:          uuid.New(),
		GroupNumber: 2,
		Movie:       &model.Movie{Title: "Alien", PosterURL: new("/alien.jpg")},
		Ratings: []*model.Rating{
			{PersonID: ana.ID, Person: ana, Score: 6},
			{PersonID: ben.ID, Person: ben, Score: 7},
		},
	}
	groups := []GroupData{
		{Number: 2, Entries: []*model.Entry{other}},
		{Number: 1, Entries: []*model.Entry{entry}},
	}
	filter := RatingFilter{Waiting: []Waiting{{Person: ben, Count: 1}}}
	addMovie := []string{"Add movie", `id="movie-search"`, `id="add-group-select"`, "/api/tmdb/search", `id="search-results"`}
	reorder := []string{"sortable-grid", "draggable-item", `draggable="true"`, `draggable="false"`, "Drag to reorder"}

	data := DashboardData{Groups: groups, Persons: persons, CurrentGroup: 2, Filter: filter}
	visitor := render(t, DashboardPage(data))
	assertOmits(t, visitor, addMovie...)
	assertOmits(t, visitor, reorder...)
	assertContains(t, visitor, "Heat", "Alien", "1 out of 8", "1 out of 9")

	data.Authenticated = true
	signedIn := render(t, DashboardPage(data))
	assertContains(t, signedIn, addMovie...)
	assertContains(t, signedIn, reorder...)
	assertOmits(t, signedIn, "disabled")

	data.Filter.Needs = ben
	filtered := render(t, DashboardPage(data))
	assertContains(t, filtered, addMovie...)
	assertOmits(t, filtered, reorder...)
	assertOmits(t, filtered, "Alien", `id="group-2"`)

	for _, html := range []string{visitor, signedIn, filtered} {
		assertContains(t, html, `id="dashboard-content" hx-history="false"`, `href="/movies/`+entry.ID.String()+`"`, `title="Ana: 8.0"`, `rating-missing person-mint" title="Waiting on Ben"`)
		assertOmits(t, html, "Waiting on Ana")
	}
}

func TestDashboardEmptyStateMatchesVisitor(t *testing.T) {
	visitor := render(t, DashboardContent(DashboardData{CurrentGroup: 1}))
	assertOmits(t, visitor, "Search for a movie above")
	assertContains(t, visitor, "Check back after the next movie night.")
	signedIn := render(t, DashboardContent(DashboardData{CurrentGroup: 1, Authenticated: true}))
	assertContains(t, signedIn, "Search for a movie above to start your collection.")
}
