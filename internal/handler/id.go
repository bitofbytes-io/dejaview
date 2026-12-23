package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const (
	invalidEntryID  = "Invalid entry ID"
	invalidPersonID = "Invalid person ID"
)

// parseIDParam writes the 400 response if the route's {id} is not a UUID.
func parseIDParam(w http.ResponseWriter, r *http.Request, message string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, message, http.StatusBadRequest)
		return uuid.Nil, false
	}
	return id, true
}
