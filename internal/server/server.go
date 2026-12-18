package server

import (
	"net/http"
	"time"

	"github.com/drywaters/dejaview/internal/auth"
	"github.com/drywaters/dejaview/internal/config"
	"github.com/drywaters/dejaview/internal/handler"
	"github.com/drywaters/dejaview/internal/metrics"
	"github.com/drywaters/dejaview/internal/middleware"
	"github.com/drywaters/dejaview/internal/repository"
	"github.com/drywaters/dejaview/internal/session"
	"github.com/drywaters/dejaview/internal/tmdb"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

// Failed logins allowed in each window, per client IP and from all clients.
// Counters are in memory, per replica.
const (
	maxLoginFailuresPerIP = 10
	maxLoginFailures      = 50
	loginFailureWindow    = 15 * time.Minute
)

// Dependencies names the services used by the public router. Metrics may be nil.
type Dependencies struct {
	DB      handler.Pinger
	Movies  *repository.MovieRepository
	Entries *repository.EntryRepository
	People  *repository.PersonRepository
	Ratings *repository.RatingRepository
	Stats   *repository.StatsRepository
	TMDB    *tmdb.Client
	Metrics *metrics.Metrics
}

// NewRouter builds the public HTTP routes and their shared middleware.
func NewRouter(cfg *config.Config, deps Dependencies) *chi.Mux {
	r := chi.NewRouter()

	// Middleware
	r.Use(middleware.SecurityHeaders(cfg.SecureCookies))
	r.Use(chimw.RequestID)
	r.Use(middleware.RealIP(cfg.TrustedProxies))
	// Outside Recoverer so panics count as 500s. /metrics is served only on
	// the internal metrics listener, never on this router.
	r.Use(middleware.Logger(deps.Metrics.RecordRequest))
	r.Use(chimw.Recoverer)
	r.Use(http.NewCrossOriginProtection().Handler)

	// Static files
	const staticCacheControl = "public, max-age=86400"
	fileServer := http.FileServer(http.Dir("static"))
	r.Handle("/static/*", withCacheControl(staticCacheControl, http.StripPrefix("/static/", fileServer)))

	// Root-level static files
	for _, file := range []string{
		"favicon.ico",
		"apple-touch-icon.png",
		"favicon-16x16.png",
		"favicon-32x32.png",
		"android-chrome-192x192.png",
		"android-chrome-512x512.png",
		"site.webmanifest",
	} {
		r.Get("/"+file, serveStaticFile("static/"+file))
	}

	// Health checks: /health is liveness, /ready also pings the database
	healthHandler := handler.NewHealthHandler(deps.DB)
	r.Get("/health", healthHandler.Health)
	r.Get("/ready", healthHandler.Ready)

	// Auth handlers
	sessionManager := session.NewManager(cfg.APIToken, 90*24*time.Hour, cfg.SecureCookies, cfg.SessionEpoch)
	loginLimiter := auth.NewLoginLimiter(maxLoginFailuresPerIP, maxLoginFailures, loginFailureWindow)
	authHandler := handler.NewAuthHandler(cfg.APIToken, sessionManager, loginLimiter, deps.Metrics)
	r.Get("/login", authHandler.LoginPage)
	r.Post("/login", authHandler.Login)
	r.Post("/logout", authHandler.Logout)

	// Protected routes
	r.Group(func(r chi.Router) {
		r.Use(middleware.Auth(sessionManager))

		// Dashboard
		dashboardHandler := handler.NewDashboardHandler(deps.Entries, deps.People, cfg.SecureCookies)
		r.Get("/", dashboardHandler.DashboardPage)
		r.Get("/dashboard-content", dashboardHandler.DashboardContent)

		// Stats
		statsHandler := handler.NewStatsHandler(deps.Stats)
		r.Get("/stats", statsHandler.StatsPage)

		// People
		peopleHandler := handler.NewPeopleHandler(deps.People)
		r.Get("/people", peopleHandler.PeoplePage)
		r.Post("/people", peopleHandler.Create)
		r.Post("/people/{id}", peopleHandler.Update)
		r.Post("/people/{id}/delete", peopleHandler.Delete)

		// Movie detail page
		movieHandler := handler.NewMovieHandler(deps.Movies, deps.Entries, deps.People, deps.TMDB.WithMetrics(deps.Metrics), deps.Metrics)
		r.Get("/movies/{id}", movieHandler.MovieDetailPage)

		// TMDB API endpoints
		r.Get("/api/tmdb/search", movieHandler.SearchTMDB)
		r.Post("/api/tmdb/add", movieHandler.AddFromTMDB)

		// Entry API endpoints
		entryHandler := handler.NewEntryHandler(deps.Entries)
		r.Put("/api/entries/{id}", entryHandler.Update)
		r.Delete("/api/entries/{id}", entryHandler.Delete)

		// Group reordering
		r.Post("/api/groups/{num}/reorder", entryHandler.Reorder)

		// Rating API endpoints
		ratingHandler := handler.NewRatingHandler(deps.Ratings, deps.Entries, deps.People, deps.Metrics)
		r.Put("/api/entries/{id}/ratings", ratingHandler.SaveRatings)
	})

	return r
}

func serveStaticFile(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, path)
	}
}

func withCacheControl(cacheControl string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", cacheControl)
		next.ServeHTTP(w, r)
	})
}
