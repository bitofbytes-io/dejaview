package pages

import (
	"strings"
	"testing"

	"github.com/drywaters/dejaview/internal/model"
	"github.com/google/uuid"
)

func TestStatsPageRendersRatingDistributions(t *testing.T) {
	daniel := &model.Person{ID: uuid.New(), Initial: "D", Name: "Daniel", Color: "mint"}
	jennifer := &model.Person{ID: uuid.New(), Initial: "J", Name: "Jennifer", Color: "rose"}
	danielDist := model.RatingDistribution{Person: daniel, Count: 4, Mean: 7.5}
	danielDist.Buckets[6], danielDist.Buckets[8] = 1, 3
	jenniferDist := model.RatingDistribution{Person: jennifer, Count: 1, Mean: 3}
	jenniferDist.Buckets[3] = 1
	// Zero is a valid score, so a person can have it in their histogram.
	sam := &model.Person{ID: uuid.New(), Initial: "S", Name: "Sam", Color: "amber"}
	samDist := model.RatingDistribution{Person: sam, Count: 3, Mean: 0.3}
	samDist.Buckets[0], samDist.Buckets[1] = 2, 1

	html := render(t, StatsPage(&model.StatsData{
		TotalMoviesWatched: 2,
		Distributions:      []model.RatingDistribution{danielDist, jenniferDist, samDist},
	}, false))
	assertContains(t, html,
		"How Everyone Rates",
		`aria-label="Daniel&#39;s scores: 4 ratings · most often 8"`,
		`aria-label="Jennifer&#39;s scores: 1 rating · most often 3"`,
		"7.5",
		"3 ratings of 8",
		"1 rating of 6",
		"0 ratings of 1",
		"2 ratings of 0",
		"3 ratings · most often 0",
		"distribution-bar-12",
		"distribution-bar-4",
		"distribution-bar-0",
		`<span class="distribution-count" aria-hidden="true">3</span>`,
		`<span class="distribution-tick" aria-hidden="true">0</span>`,
	)
	// Every person's chart shows all eleven whole-point buckets, 0 through 10.
	if got, want := strings.Count(html, `class="distribution-col"`), 3*model.RatingBuckets; got != want {
		t.Errorf("found %d distribution columns, want %d", got, want)
	}
}
