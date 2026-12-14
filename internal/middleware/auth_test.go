package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/drywaters/dejaview/internal/session"
)

func TestAuth(t *testing.T) {
	manager := session.NewManager("secret", time.Hour, false, 0)
	signed, err := manager.NewCookie()
	if err != nil {
		t.Fatal(err)
	}
	invalid := &http.Cookie{Name: session.CookieName, Value: "secret"}
	for _, tc := range []struct {
		name, method, path string
		cookie             *http.Cookie
		authorization      string
		status             int
		authenticated      bool
	}{
		{"public movie", http.MethodGet, "/movies/123", nil, "", http.StatusNoContent, false},
		{"head", http.MethodHead, "/movies/123", nil, "", http.StatusNoContent, false},
		{"options", http.MethodOptions, "/movies/123", nil, "", http.StatusNoContent, false},
		{"signed public read", http.MethodGet, "/", signed, "", http.StatusNoContent, true},
		{"signed write", http.MethodPost, "/api/tmdb/add", signed, "", http.StatusNoContent, true},
		{"anonymous write", http.MethodPost, "/api/tmdb/add", nil, "", http.StatusUnauthorized, false},
		{"bearer token", http.MethodPost, "/api/tmdb/add", nil, "Bearer secret", http.StatusUnauthorized, false},
		{"bearer with signed cookie", http.MethodPost, "/api/tmdb/add", signed, "Bearer secret", http.StatusUnauthorized, false},
		{"invalid cookie", http.MethodPost, "/api/tmdb/add", invalid, "", http.StatusUnauthorized, false},
		{"API root", http.MethodGet, "/api", nil, "", http.StatusUnauthorized, false},
		{"private movies index", http.MethodGet, "/movies", nil, "", http.StatusSeeOther, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.cookie != nil {
				req.AddCookie(tc.cookie)
			}
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status != http.StatusNoContent {
					t.Fatal("rejected request reached the handler")
				}
				if got := IsAuthenticated(r.Context()); got != tc.authenticated {
					t.Errorf("IsAuthenticated=%t, want %t", got, tc.authenticated)
				}
				w.WriteHeader(http.StatusNoContent)
			})
			rec := httptest.NewRecorder()
			Auth(manager)(next).ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			if tc.cookie == invalid {
				cookies := rec.Result().Cookies()
				if len(cookies) != 1 || cookies[0].Name != session.CookieName || cookies[0].MaxAge != -1 {
					t.Errorf("invalid cookie not cleared: %v", cookies)
				}
			}
			if tc.status == http.StatusSeeOther && rec.Header().Get("Location") != "/login?redirect=%2Fmovies" {
				t.Errorf("unexpected login redirect %q", rec.Header().Get("Location"))
			}
		})
	}
	if IsAuthenticated(t.Context()) {
		t.Fatal("context without Auth reported as authenticated")
	}
}
