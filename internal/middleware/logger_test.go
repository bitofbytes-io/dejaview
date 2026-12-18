package middleware

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAccessLogAndMetrics(t *testing.T) {
	for _, tc := range []struct {
		path   string
		status int
		want   int
		level  string
	}{
		{"/health", 0, 200, "DEBUG"},
		{"/empty", 204, 204, "DEBUG"},
		{"/missing", 404, 404, "WARN"},
		{"/failed", 500, 500, "ERROR"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var buf bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
			defer slog.SetDefault(previous)

			var recorded []int
			logRequest := Logger(func(_ *http.Request, status int, _ time.Duration) {
				recorded = append(recorded, status)
			})
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
			})
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			logRequest(next).ServeHTTP(httptest.NewRecorder(), req)
			if len(recorded) != 1 || recorded[0] != tc.want {
				t.Fatalf("recorded %v, want one %d", recorded, tc.want)
			}
			for _, want := range []string{"http request", "path=" + tc.path, "status=" + strconv.Itoa(tc.want), "level=" + tc.level} {
				if !strings.Contains(buf.String(), want) {
					t.Errorf("log output %q missing %q", buf.String(), want)
				}
			}
		})
	}
}
