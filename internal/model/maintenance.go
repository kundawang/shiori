package model

import "time"

// MaintenanceAction is the fixed, closed set of restricted bookmark
// maintenance operations. Clients may only select from these constants;
// no command string or file path is ever accepted from a client.
type MaintenanceAction string

const (
	// MaintenanceActionRebuildReadable re-downloads the bookmarked page and
	// regenerates only the readable content (title/excerpt/author/content/html),
	// leaving the offline archive, thumbnail and ebook untouched.
	MaintenanceActionRebuildReadable MaintenanceAction = "rebuild_readable"
	// MaintenanceActionClearArchive removes only the offline archive file of
	// a bookmark, leaving the readable content and every other artifact
	// untouched.
	MaintenanceActionClearArchive MaintenanceAction = "clear_archive"
)

// IsValid reports whether the action is part of the allowed action set.
func (a MaintenanceAction) IsValid() bool {
	switch a {
	case MaintenanceActionRebuildReadable, MaintenanceActionClearArchive:
		return true
	default:
		return false
	}
}

// MaintenanceJobStatus is the lifecycle state of a maintenance job.
type MaintenanceJobStatus string

const (
	// MaintenanceJobStatusPending means the job has been accepted and is
	// waiting to run.
	MaintenanceJobStatusPending MaintenanceJobStatus = "pending"
	// MaintenanceJobStatusRunning means the job is currently executing.
	MaintenanceJobStatusRunning MaintenanceJobStatus = "running"
	// MaintenanceJobStatusSucceeded means the job finished successfully and
	// the requested change is durable.
	MaintenanceJobStatusSucceeded MaintenanceJobStatus = "succeeded"
	// MaintenanceJobStatusFailed means the job failed; the original content
	// or file is guaranteed to be unchanged and no success is reported.
	MaintenanceJobStatusFailed MaintenanceJobStatus = "failed"
)

// IsFinal reports whether the status is a terminal state.
func (s MaintenanceJobStatus) IsFinal() bool {
	return s == MaintenanceJobStatusSucceeded || s == MaintenanceJobStatusFailed
}

// MaintenanceJob is a queryable record of a restricted maintenance action.
type MaintenanceJob struct {
	ID         string               `json:"id"`
	BookmarkID int                  `json:"bookmark_id"`
	Action     MaintenanceAction    `json:"action"`
	Status     MaintenanceJobStatus `json:"status"`
	// Error holds the human readable failure reason. It is empty while the
	// job is pending, running or has succeeded.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
