package middleware

import (
	"log/slog"
	"net/http"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"
)

// Logger measures the response once for both the access log and metrics.
func Logger(record func(*http.Request, int, time.Duration)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)

			defer func() {
				status := ww.Status()
				if status == 0 {
					status = http.StatusOK
				}
				duration := time.Since(start)
				record(r, status, duration)
				attrs := []any{
					"method", r.Method,
					"path", r.URL.Path,
					"status", status,
					"bytes", ww.BytesWritten(),
					"duration", duration.String(),
					"request_id", chimw.GetReqID(r.Context()),
				}
				switch {
				case status >= http.StatusInternalServerError:
					slog.Error("http request", attrs...)
				case status >= http.StatusBadRequest:
					slog.Warn("http request", attrs...)
				default:
					slog.Debug("http request", attrs...)
				}
			}()

			next.ServeHTTP(ww, r)
		})
	}
}
