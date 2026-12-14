package pages

import "testing"

func TestMovieDetailPageShowsSavedMetadata(t *testing.T) {
	entry, persons := ratedEntry()
	imdb := "tt0113277"
	synopsis := "A crew plans one last heist."
	entry.Movie.Synopsis = &synopsis
	entry.Movie.IMDBId = &imdb
	entry.Movie.MetadataJSON = []byte(`{"tagline":"A cop & a thief","backdrop_path":"/heat.jpg","genres":[{"id":80,"name":"Crime"},{"id":18,"name":"Drama"}]}`)

	html := render(t, MovieDetailPage(entry, persons, false))
	assertContains(t, html,
		`src="https://image.tmdb.org/t/p/w1280/heat.jpg"`,
		`class="detail-tagline">A cop &amp; a thief</p>`,
		`>Crime</span>`,
		`>Drama</span>`,
		`href="https://www.imdb.com/title/tt0113277/"`,
		`rel="noopener noreferrer"`,
		synopsis,
	)
}

func TestMovieDetailPageOmitsMissingMetadata(t *testing.T) {
	entry, persons := ratedEntry()
	for name, raw := range map[string]string{
		"no metadata":     "",
		"empty fields":    `{"tagline":"","backdrop_path":null,"genres":[]}`,
		"malformed":       `{"tagline":`,
		"unsafe backdrop": `{"backdrop_path":"https://evil.example/x.jpg"}`,
	} {
		t.Run(name, func(t *testing.T) {
			entry.Movie.MetadataJSON = []byte(raw)
			html := render(t, MovieDetailPage(entry, persons, false))
			assertContains(t, html, "Heat")
			assertOmits(t, html, "detail-backdrop", "detail-tagline", "detail-tags", "imdb.com", "evil.example", "Overview")
		})
	}
}
