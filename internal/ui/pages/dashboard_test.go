package pages

import (
	"strings"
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
	assertContains(t, filtered, "Waiting for Ben to rate", `href="/?needs="`, "Show all movies")
	assertOmits(t, filtered, reorder...)
	assertOmits(t, filtered, "Alien", `id="group-2"`)

	for _, html := range []string{visitor, signedIn, filtered} {
		assertContains(t, html, `id="dashboard-content" hx-history="false"`, `href="/movies/`+entry.ID.String()+`"`, `title="Ana: 8.0"`, `rating-missing person-mint" title="Waiting on Ben"`)
		assertOmits(t, html, "Waiting on Ana")
	}
}

func TestDashboardEmptyStateMatchesVisitor(t *testing.T) {
	visitor := render(t, DashboardContent(DashboardData{CurrentGroup: 1}))
	assertOmits(t, visitor, "Choose Add movie")
	assertContains(t, visitor, "Check back after the next movie night.")
	signedIn := render(t, DashboardContent(DashboardData{CurrentGroup: 1, Authenticated: true}))
	assertContains(t, signedIn, "Choose Add movie to start your collection.")
}

func TestLivingRoomTapeDataAndReordering(t *testing.T) {
	entry, people := ratedEntry()
	entry.Movie.MetadataJSON = []byte(`{"backdrop_path":"/scene.jpg"}`)
	entry.Movie.ReleaseYear = new(1995)
	entry.Movie.RuntimeMinutes = new(170)
	entry.Movie.PosterURL = new("/heat.jpg")
	other := &model.Entry{ID: uuid.New(), GroupNumber: 1, Movie: &model.Movie{Title: "Alien"}}
	data := DashboardData{
		Persons: people, CurrentGroup: 1, Authenticated: true,
		Groups: []GroupData{{Number: 1, Entries: []*model.Entry{entry, other}}},
	}
	html := render(t, DashboardPage(data))
	assertContains(t, html, `class="group-name" aria-hidden="true"`, `id="view-group"`, "Group 01",
		`data-backdrop="https://image.tmdb.org/t/p/w780/scene.jpg"`,
		`data-runtime="2h 50m"`, `data-poster="/heat.jpg"`, `data-picker="Ben"`, `data-year="1995"`,
		`data-count="2"`, `data-capacity="8"`, `aria-label="Move Heat later"`, `aria-label="Move Alien earlier"`,
		`data-deck="random"`, "Rate movie", "Reorder tapes")
	assertOmits(t, html, "<img ")

	data.Authenticated = false
	visitor := render(t, DashboardPage(data))
	assertContains(t, visitor, "View movie", "Next tape")
	assertOmits(t, visitor, "Rate movie", "Reorder tapes", "data-move=", `id="add-movie"`)

	data.Authenticated = true
	data.Filter = RatingFilter{Needs: people[1], Waiting: []Waiting{{Person: people[1], Count: 2}}}
	filtered := render(t, DashboardContent(data))
	assertOmits(t, filtered, "Reorder tapes", "data-move=")
}

func TestTapeNumbersUseSavedPositions(t *testing.T) {
	newest, people := ratedEntry()
	newest.Position = 9
	newest.GroupNumber = 2
	newest.Movie.Title = "Ninth pick"
	previous := &model.Entry{ID: uuid.New(), GroupNumber: 2, Position: 8, Movie: &model.Movie{Title: "Tenet"}}
	old := &model.Entry{ID: uuid.New(), GroupNumber: 1, Position: 1, Movie: &model.Movie{Title: "Old pick"}}
	data := DashboardData{Persons: people, CurrentGroup: 2, Authenticated: true,
		Groups: []GroupData{{Number: 2, Entries: []*model.Entry{newest, previous}}, {Number: 1, Entries: []*model.Entry{old}}}}
	assertTape := func(html, title, number string) {
		t.Helper()
		assertContains(t, html, `class="tape-number" aria-hidden="true">`+number+`</span> <span class="tape-title">`+title+`</span>`)
	}
	html := render(t, DashboardContent(data))
	assertTape(html, "Ninth pick", "09")
	assertTape(html, "Tenet", "08")
	assertTape(html, "Old pick", "01")
	if strings.Index(html, "Ninth pick") >= strings.Index(html, "Tenet") || strings.Index(html, "Tenet") >= strings.Index(html, "Old pick") {
		t.Fatal("newest-first group order changed")
	}
	data.Filter = RatingFilter{Needs: people[0], Waiting: []Waiting{{Person: people[0], Count: 2}}}
	filtered := render(t, DashboardContent(data))
	assertOmits(t, filtered, "Ninth pick", "Reorder tapes")
	assertTape(filtered, "Tenet", "08")
	assertTape(filtered, "Old pick", "01")
}
