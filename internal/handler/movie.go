package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/drywaters/dejaview/internal/metrics"
	"github.com/drywaters/dejaview/internal/middleware"
	"github.com/drywaters/dejaview/internal/model"
	"github.com/drywaters/dejaview/internal/repository"
	"github.com/drywaters/dejaview/internal/tmdb"
	"github.com/drywaters/dejaview/internal/ui/pages"
	"github.com/drywaters/dejaview/internal/ui/partials"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// MovieHandler handles movie-related requests
type MovieHandler struct {
	metrics    *metrics.Metrics
	movieRepo  movieRepository
	entryRepo  movieEntryRepository
	personRepo personRepository
	tmdbClient tmdbClient
}

type movieRepository interface {
	LookupIDByTMDBID(ctx context.Context, tmdbID int) (uuid.UUID, bool, error)
	Create(ctx context.Context, input model.CreateMovieInput) (uuid.UUID, error)
}

type movieEntryRepository interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Entry, error)
	CheckGroup(ctx context.Context, group int) error
	GroupState(ctx context.Context) (model.EntryGroupState, error)
	Create(ctx context.Context, input model.CreateEntryInput) (*model.Entry, error)
}

type tmdbClient interface {
	Search(ctx context.Context, query string) (*tmdb.SearchResponse, error)
	GetMovie(ctx context.Context, tmdbID int) (*tmdb.MovieDetails, error)
	PosterURL(path string, size string) string
}

// NewMovieHandler creates a new MovieHandler
func NewMovieHandler(movieRepo *repository.MovieRepository, entryRepo *repository.EntryRepository, personRepo *repository.PersonRepository, tmdbClient *tmdb.Client, m *metrics.Metrics) *MovieHandler {
	return &MovieHandler{
		metrics:    m,
		movieRepo:  movieRepo,
		entryRepo:  entryRepo,
		personRepo: personRepo,
		tmdbClient: tmdbClient,
	}
}

// MovieDetailPage renders the movie detail page
func (h *MovieHandler) MovieDetailPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	entryIDStr := chi.URLParam(r, "id")
	entryID, err := uuid.Parse(entryIDStr)
	if err != nil {
		http.Error(w, "Invalid entry ID", http.StatusBadRequest)
		return
	}

	entry, err := h.entryRepo.GetByID(ctx, entryID)
	if err != nil {
		slog.Error("failed to get entry", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if entry == nil {
		http.NotFound(w, r)
		return
	}

	persons, err := h.personRepo.GetAll(ctx)
	if err != nil {
		slog.Error("failed to get persons", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	isAuthenticated := middleware.IsAuthenticated(r.Context())
	if err := pages.MovieDetailPage(entry, persons, isAuthenticated).Render(ctx, w); err != nil {
		slog.Error("failed to render movie detail page", "error", err)
	}
}

// SearchTMDB handles TMDB movie search
func (h *MovieHandler) SearchTMDB(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := strings.TrimSpace(r.URL.Query().Get("q"))

	if query == "" {
		if err := partials.SearchResults(nil).Render(ctx, w); err != nil {
			slog.Error("failed to render empty search results", "error", err)
		}
		return
	}
	if len(query) > 120 {
		http.Error(w, "Search query too long", http.StatusBadRequest)
		return
	}

	results, err := h.tmdbClient.Search(ctx, query)
	if err != nil {
		slog.Error("TMDB search failed", "error", err)
		http.Error(w, "Search failed", http.StatusInternalServerError)
		return
	}

	if err := partials.SearchResults(results.Results).Render(ctx, w); err != nil {
		slog.Error("failed to render search results", "error", err)
	}
}

// AddFromTMDB adds a movie from TMDB to the library
func (h *MovieHandler) AddFromTMDB(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if err := parseLimitedForm(w, r); err != nil {
		if !requestBodyTooLarge(w, err) {
			http.Error(w, "Invalid form data", http.StatusBadRequest)
		}
		return
	}

	tmdbID, err := strconv.Atoi(r.FormValue("tmdb_id"))
	if err != nil {
		http.Error(w, "Invalid TMDB ID", http.StatusBadRequest)
		return
	}

	// Reject a stale group before storing a new movie for it; Create checks
	// again under the group's lock.
	groupNumber, err := strconv.Atoi(r.FormValue("group_number"))
	if err != nil {
		rejectAddGroup(w)
		return
	}
	state, err := h.entryRepo.GroupState(ctx)
	if err != nil {
		slog.Error("failed to read group state", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if supplied := r.FormValue("group_version"); supplied != "" {
		parsed, err := strconv.ParseInt(supplied, 10, 64)
		if err != nil || parsed < 0 {
			http.Error(w, "Invalid group_version", http.StatusBadRequest)
			return
		}
		if parsed != state.Version {
			rejectChangedGroup(w)
			return
		}
	}
	if err := h.entryRepo.CheckGroup(ctx, groupNumber); errors.Is(err, repository.ErrInvalidGroup) {
		rejectAddGroup(w)
		return
	} else if err != nil {
		slog.Error("failed to check group", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	movieID, reused, err := h.movieRepo.LookupIDByTMDBID(ctx, tmdbID)
	if err != nil {
		slog.Error("failed to check existing movie", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if !reused {
		var ok bool
		movieID, ok = h.fetchAndStoreMovie(ctx, w, tmdbID)
		if !ok {
			return
		}
	}

	entry, err := h.entryRepo.Create(ctx, model.CreateEntryInput{
		MovieID:      movieID,
		GroupNumber:  groupNumber,
		GroupVersion: &state.Version,
	})
	if err != nil {
		result := "failure"
		if errors.Is(err, repository.ErrCommitOutcomeUnknown) {
			result = "unknown"
		}
		h.metrics.EntryAdded(result)

		switch {
		case errors.Is(err, repository.ErrGroupNumberingChanged):
			rejectChangedGroup(w)
		case errors.Is(err, repository.ErrInvalidGroup):
			rejectAddGroup(w)
		case errors.Is(err, repository.ErrEntryExistsInGroup):
			slog.Info("movie already in group", "movie_id", movieID, "tmdb_id", tmdbID, "group_number", groupNumber)
			w.Header().Set("HX-Trigger", fmt.Sprintf(`{"showToast": {"message": "Already in Group %d", "type": "error"}}`, groupNumber))
			http.Error(w, "Movie is already in that group", http.StatusConflict)
		default:
			slog.Error("failed to create entry", "error", err)
			http.Error(w, "Failed to create entry", http.StatusInternalServerError)
		}
		return
	}

	h.metrics.EntryAdded("success")
	slog.Info("movie entry added", "entry_id", entry.ID, "movie_id", movieID, "tmdb_id", tmdbID, "group_number", groupNumber, "reused_movie", reused)
	w.Header().Set("HX-Trigger", `{"showToast": {"message": "Movie added!", "type": "success"}, "refreshGroups": true}`)
	w.WriteHeader(http.StatusOK)
}

// fetchAndStoreMovie writes the error response and returns false on failure.
func (h *MovieHandler) fetchAndStoreMovie(ctx context.Context, w http.ResponseWriter, tmdbID int) (uuid.UUID, bool) {
	details, err := h.tmdbClient.GetMovie(ctx, tmdbID)
	if err != nil {
		slog.Error("failed to get TMDB movie", "error", err)
		http.Error(w, "Failed to fetch movie details", http.StatusInternalServerError)
		return uuid.Nil, false
	}
	if details == nil {
		http.Error(w, "Movie not found", http.StatusNotFound)
		return uuid.Nil, false
	}

	var posterURL *string
	if details.PosterPath != nil {
		url := h.tmdbClient.PosterURL(*details.PosterPath, "w500")
		posterURL = &url
	}

	// Store metadata as JSON
	metadataJSON, err := json.Marshal(details)
	if err != nil {
		slog.Error("failed to marshal TMDB metadata", "error", err, "tmdb_id", tmdbID)
		http.Error(w, "Failed to save movie metadata", http.StatusInternalServerError)
		return uuid.Nil, false
	}

	id, err := h.movieRepo.Create(ctx, model.CreateMovieInput{
		Title:          details.Title,
		ReleaseYear:    tmdb.ReleaseYear(details.ReleaseDate),
		PosterURL:      posterURL,
		Synopsis:       &details.Overview,
		RuntimeMinutes: tmdb.RuntimeMinutes(details.Runtime),
		TMDBId:         &tmdbID,
		IMDBId:         details.IMDBId,
		MetadataJSON:   metadataJSON,
	})
	if err != nil {
		slog.Error("failed to create movie", "error", err)
		http.Error(w, "Failed to save movie", http.StatusInternalServerError)
		return uuid.Nil, false
	}
	return id, true
}

// rejectAddGroup answers an add whose group is not an existing group or the
// next new one, which a stale dashboard can send, and refreshes the groups.
func rejectAddGroup(w http.ResponseWriter) {
	w.Header().Set("HX-Trigger", `{"showToast": {"message": "Pick a group from the list", "type": "error"}, "refreshGroups": true}`)
	http.Error(w, "Invalid group number", http.StatusBadRequest)
}
