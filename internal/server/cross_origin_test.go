package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/drywaters/dejaview/internal/config"
)

// TestCrossSitePostsAreRejected checks that browser POSTs from another site
// get 403 before login handling, while same-origin and non-browser POSTs pass.
func TestCrossSitePostsAreRejected(t *testing.T) {
	router := New(&config.Config{APIToken: "api-token"}, nil, nil, nil, nil, nil, nil, nil, nil).Router()
	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"cross-site Sec-Fetch-Site", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"cross-site Origin", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"same-origin Sec-Fetch-Site", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusSeeOther},
		{"same-origin Origin", map[string]string{"Origin": "http://dejaview.example"}, http.StatusSeeOther},
		{"non-browser client", nil, http.StatusSeeOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.NewReader(url.Values{"api_key": {"wrong"}}.Encode())
			req := httptest.NewRequest(http.MethodPost, "http://dejaview.example/login", body)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			if recorder.Code != tc.want {
				t.Errorf("status %d, want %d", recorder.Code, tc.want)
			}
		})
	}
}
