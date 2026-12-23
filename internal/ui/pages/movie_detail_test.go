package pages

import (
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

func ratedEntry() (*model.Entry, []*model.Person) {
	ana := &model.Person{ID: uuid.New(), Initial: "A", Name: "Ana", Color: "rose"}
	ben := &model.Person{ID: uuid.New(), Initial: "B", Name: "Ben", Color: "mint"}
	entry := &model.Entry{
		ID:               uuid.New(),
		GroupNumber:      1,
		Movie:            &model.Movie{Title: "Heat"},
		PickedByPersonID: &ben.ID,
		PickedByPerson:   ben,
		Ratings:          []*model.Rating{{PersonID: ana.ID, Person: ana, Score: 8}},
	}
	return entry, []*model.Person{ana, ben}
}

func TestMovieDetailPageControls(t *testing.T) {
	entry, persons := ratedEntry()
	edit := []string{
		`hx-put="/api/entries/` + entry.ID.String() + `/ratings"`,
		"Save ratings", `type="submit"`, "rating-input", "rating-level", "rating-clear", `value="8.0"`, `step="0.1"`,
		`name="original[` + persons[0].ID.String() + `]"`,
		`name="original[` + persons[1].ID.String() + `]"`,
		`id="picked-by"`, `for="picked-by"`, `hx-history="false"`, "hx-delete=", "Remove from collection",
	}
	readOnly := []string{"rating-score rating-high", ">8.0</span>", "Not rated", "Log in to save ratings"}
	for _, tc := range []struct {
		name                string
		authenticated       bool
		required, forbidden []string
	}{
		{"visitor", false, readOnly, edit},
		{"signed in", true, edit, []string{"rating-score", "Log in to save ratings", "disabled"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			html := render(t, MovieDetailPage(entry, persons, tc.authenticated))
			assertContains(t, html, "Picked by Ben", ">Group</span>", "1 of 2 rated", "person-mint rating-row-missing")
			assertOmits(t, html, "person-rose rating-row-missing")
			assertContains(t, html, tc.required...)
			assertOmits(t, html, tc.forbidden...)
		})
	}
}
