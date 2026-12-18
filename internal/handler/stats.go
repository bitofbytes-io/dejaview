package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/drywaters/dejaview/internal/middleware"
	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/internal/repository"
	"github.com/drywaters/dejaview/internal/stats"
	"github.com/drywaters/dejaview/internal/ui/pages"
)

const topMovieLimit = 5

// StatsHandler handles the Trophy Room.
type StatsHandler struct {
	statsRepo *repository.StatsRepository
}

// NewStatsHandler creates a new StatsHandler.
func NewStatsHandler(statsRepo *repository.StatsRepository) *StatsHandler {
	return &StatsHandler{statsRepo: statsRepo}
}

// StatsPage renders the Trophy Room.
func (h *StatsHandler) StatsPage(w http.ResponseWriter, r *http.Request) {
	statsData, err := h.buildStatsData(r.Context())
	if err != nil {
		slog.Error("failed to build trophy room data", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	isAuthenticated := middleware.IsAuthenticated(r.Context())
	if err := pages.StatsPage(statsData, isAuthenticated).Render(r.Context(), w); err != nil {
		slog.Error("failed to render trophy room", "error", err)
	}
}

func (h *StatsHandler) buildStatsData(ctx context.Context) (*model.StatsData, error) {
	queries, release, err := h.statsRepo.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	totalWatched, totalRuntime, fullyRated, err := queries.GetSummaryStats(ctx)
	if err != nil {
		return nil, err
	}
	if totalWatched == 0 {
		return &model.StatsData{}, nil
	}

	advantageHolder, advantageGroup, err := queries.GetAdvantageHolder(ctx)
	if err != nil {
		return nil, err
	}

	trophyStats, err := queries.GetTrophyStats(ctx)
	if err != nil {
		return nil, err
	}

	topMovies, err := queries.GetTopRatedMovies(ctx, topMovieLimit)
	if err != nil {
		return nil, err
	}

	genreStats, err := queries.GetGenrePickStats(ctx)
	if err != nil {
		return nil, err
	}

	decades, err := queries.GetDecadeStats(ctx)
	if err != nil {
		return nil, err
	}

	distributions, err := queries.GetRatingDistributions(ctx)
	if err != nil {
		return nil, err
	}

	monthlyPicks, err := queries.GetMonthlyPicks(ctx, time.Now())
	if err != nil {
		return nil, err
	}

	tastePairs, err := queries.GetTastePairs(ctx)
	if err != nil {
		return nil, err
	}

	mostDivisive, err := queries.GetMostDivisiveMovie(ctx)
	if err != nil {
		return nil, err
	}

	return &model.StatsData{
		AdvantageHolder:       advantageHolder,
		AdvantageGroup:        advantageGroup,
		Trophies:              stats.Trophies(trophyStats),
		TopMovies:             topMovies,
		Genres:                stats.GenreSpotlight(genreStats),
		TasteMatch:            stats.TasteMatch(trophyStats, tastePairs, mostDivisive),
		Decades:               decades,
		Distributions:         distributions,
		MonthlyPicks:          monthlyPicks,
		TotalMoviesWatched:    totalWatched,
		TotalWatchTimeMinutes: totalRuntime,
		FullyRatedMovies:      fullyRated,
	}, nil
}
