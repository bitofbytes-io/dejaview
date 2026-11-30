package handler

import (
	"context"
	"fmt"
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
	advantageHolder, advantageGroup, err := h.statsRepo.GetAdvantageHolder(ctx)
	if err != nil {
		return nil, fmt.Errorf("get advantage holder: %w", err)
	}

	trophyStats, err := h.statsRepo.GetTrophyStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("get trophy stats: %w", err)
	}

	topMovies, err := h.statsRepo.GetTopRatedMovies(ctx, topMovieLimit)
	if err != nil {
		return nil, fmt.Errorf("get top rated movies: %w", err)
	}

	genreStats, err := h.statsRepo.GetGenrePickStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("get genre pick stats: %w", err)
	}

	decades, err := h.statsRepo.GetDecadeStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("get decade stats: %w", err)
	}

	distributions, err := h.statsRepo.GetRatingDistributions(ctx)
	if err != nil {
		return nil, fmt.Errorf("get rating distributions: %w", err)
	}

	monthlyPicks, err := h.statsRepo.GetMonthlyPicks(ctx, time.Now())
	if err != nil {
		return nil, fmt.Errorf("get monthly picks: %w", err)
	}

	tastePairs, err := h.statsRepo.GetTastePairs(ctx)
	if err != nil {
		return nil, fmt.Errorf("get taste pairs: %w", err)
	}

	mostDivisive, err := h.statsRepo.GetMostDivisiveMovie(ctx)
	if err != nil {
		return nil, fmt.Errorf("get most divisive movie: %w", err)
	}

	totalWatched, totalRuntime, fullyRated, err := h.statsRepo.GetSummaryStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("get summary stats: %w", err)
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
