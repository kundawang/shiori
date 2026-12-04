package api_v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-shiori/shiori/internal/http/middleware"
	"github.com/go-shiori/shiori/internal/http/response"
	"github.com/go-shiori/shiori/internal/model"
)

// maintenancePayload is the only accepted request body for bookmark
// maintenance actions. It contains no command string and no file path: the
// action is a fixed enum validated against model.MaintenanceAction, and the
// target is always a numeric bookmark ID taken from the URL.
type maintenancePayload struct {
	Action model.MaintenanceAction `json:"action"`
}

func (p *maintenancePayload) IsValid() error {
	if !p.Action.IsValid() {
		return errors.New("action must be one of: rebuild_readable, clear_archive")
	}
	return nil
}

// HandleBookmarkMaintenance enqueues a restricted maintenance action for a
// single bookmark.
//
//	@Summary					Run a restricted maintenance action on a bookmark.
//	@Tags						Auth
//	@securityDefinitions.apikey	ApiKeyAuth
//	@Param						id		path	int					true	"Bookmark ID"
//	@Param						payload	body	maintenancePayload	true	"Maintenance action"
//	@Produce					json
//	@Success					202	{object}	model.MaintenanceJob
//	@Failure					400	{object}	nil	"Invalid bookmark ID, payload or action"
//	@Failure					401	{object}	nil	"Authentication required"
//	@Failure					403	{object}	nil	"Admin access required"
//	@Failure					404	{object}	nil	"Bookmark not found"
//	@Router						/api/v1/bookmarks/{id}/maintenance [post]
func HandleBookmarkMaintenance(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInAdmin(deps, c); err != nil {
		// The middleware has already written the correct response
		// (401 when unauthenticated, 403 when logged in but not an owner).
		return
	}

	bookmarkID, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil || bookmarkID <= 0 {
		response.SendError(c, http.StatusBadRequest, "Invalid bookmark ID")
		return
	}

	var payload maintenancePayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request payload")
		return
	}

	if err := payload.IsValid(); err != nil {
		response.SendError(c, http.StatusBadRequest, err.Error())
		return
	}

	job, err := deps.Domains().Maintenance().Enqueue(c.Request().Context(), bookmarkID, payload.Action)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrBookmarkNotFound):
			response.SendError(c, http.StatusNotFound, "Bookmark not found")
		case errors.Is(err, model.ErrBookmarkInvalidID), errors.Is(err, model.ErrInvalidMaintenanceAction):
			response.SendError(c, http.StatusBadRequest, err.Error())
		default:
			deps.Logger().WithError(err).Error("failed to enqueue maintenance job")
			response.SendInternalServerError(c)
		}
		return
	}

	response.SendJSON(c, http.StatusAccepted, job)
}

// HandleBookmarkMaintenanceJob returns the current state of a maintenance
// job, including its terminal error message when it failed.
//
//	@Summary					Get the status of a bookmark maintenance job.
//	@Tags						Auth
//	@securityDefinitions.apikey	ApiKeyAuth
//	@Param						jobId	path	string	true	"Maintenance job ID"
//	@Produce					json
//	@Success					200	{object}	model.MaintenanceJob
//	@Failure					401	{object}	nil	"Authentication required"
//	@Failure					403	{object}	nil	"Admin access required"
//	@Failure					404	{object}	nil	"Job not found"
//	@Router						/api/v1/bookmarks/maintenance/jobs/{jobId} [get]
func HandleBookmarkMaintenanceJob(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInAdmin(deps, c); err != nil {
		// The middleware has already written the correct response.
		return
	}

	jobID := c.Request().PathValue("jobId")
	if jobID == "" {
		response.SendError(c, http.StatusBadRequest, "Invalid job ID")
		return
	}

	job, err := deps.Domains().Maintenance().GetJob(c.Request().Context(), jobID)
	if err != nil {
		if errors.Is(err, model.ErrMaintenanceJobNotFound) {
			response.SendError(c, http.StatusNotFound, "Maintenance job not found")
			return
		}
		deps.Logger().WithError(err).Error("failed to fetch maintenance job")
		response.SendInternalServerError(c)
		return
	}

	response.SendJSON(c, http.StatusOK, job)
}
