package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

type pingerFunc func(ctx context.Context) error

func (f pingerFunc) Ping(ctx context.Context) error { return f(ctx) }

func TestHealthDoesNotPing(t *testing.T) {
	h := NewHealthHandler(pingerFunc(func(context.Context) error {
		t.Fatal("/health must not ping the database")
		return nil
	}))
	h.Health(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))
}

func TestReadyBoundsPing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := NewHealthHandler(pingerFunc(func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if !ok {
				t.Fatal("ping context has no deadline")
			}
			if remaining := time.Until(deadline); remaining != readyTimeout {
				t.Fatalf("ping deadline %s away, want %s", remaining, readyTimeout)
			}
			<-ctx.Done()
			return ctx.Err()
		}))
		rec := httptest.NewRecorder()
		h.Ready(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", rec.Code)
		}
	})
}
