package handlers

import (
	"net/http"

	"github.com/go-shiori/shiori/internal/http/response"
	"github.com/go-shiori/shiori/internal/model"
)

// HandleLiveness handles the liveness check endpoint
func HandleLiveness(deps model.Dependencies, c model.WebContext) {
	response.SendJSON(c, http.StatusOK, struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
		Date    string `json:"date"`
	}{
		Version: model.BuildVersion,
		Commit:  model.BuildCommit,
		Date:    model.BuildDate,
	})
}

// HandleReadiness handles the readiness check endpoint. It reports success only
// once the application has finished initializing (database connected, migrations
// applied), so orchestrators can tell "still waiting for the database" apart
// from "ready to serve traffic".
func HandleReadiness(deps model.Dependencies, c model.WebContext) {
	if !deps.IsReady() {
		response.SendJSON(c, http.StatusServiceUnavailable, struct {
			Status string `json:"status"`
		}{Status: "not ready"})
		return
	}

	response.SendJSON(c, http.StatusOK, struct {
		Status string `json:"status"`
	}{Status: "ready"})
}
