// Package metrictest checks samples exposed by a private Prometheus handler.
package metrictest

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Scrape returns the text exposed by the private metrics endpoint.
func Scrape(t *testing.T, handler http.Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape status %d", rec.Code)
	}
	return rec.Body.String()
}

// AssertCounters checks the complete set of samples, including unexpected labels.
func AssertCounters(t *testing.T, handler http.Handler, family string, want map[string]float64) {
	t.Helper()
	got := map[string]float64{}
	for _, line := range strings.Split(Scrape(t, handler), "\n") {
		if !strings.HasPrefix(line, family+"{") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			t.Fatalf("invalid counter sample %q", line)
		}
		n, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		got[strings.TrimPrefix(fields[0], family)] = n
	}
	if !maps.Equal(got, want) {
		t.Fatalf("%s: got %v, want %v", family, got, want)
	}
}
