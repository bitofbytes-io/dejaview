package pages

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
)

func render(t *testing.T, c templ.Component) string {
	t.Helper()
	var buf bytes.Buffer
	if err := c.Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func assertContains(t *testing.T, html string, required ...string) {
	t.Helper()
	for _, want := range required {
		if !strings.Contains(html, want) {
			t.Errorf("rendered HTML is missing %q", want)
		}
	}
}

func assertOmits(t *testing.T, html string, forbidden ...string) {
	t.Helper()
	for _, unwanted := range forbidden {
		if strings.Contains(html, unwanted) {
			t.Errorf("rendered HTML unexpectedly contains %q", unwanted)
		}
	}
}
