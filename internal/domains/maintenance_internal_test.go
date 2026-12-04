package domains

import (
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/stretchr/testify/require"
)

// newJobEntry builds a registry entry for pruning tests without touching any
// external dependency.
func newJobEntry(id string, status model.MaintenanceJobStatus, updatedAt time.Time) *maintenanceJobEntry {
	return &maintenanceJobEntry{
		job: model.MaintenanceJob{
			ID:         id,
			BookmarkID: 1,
			Action:     model.MaintenanceActionClearArchive,
			Status:     status,
			CreatedAt:  updatedAt,
			UpdatedAt:  updatedAt,
		},
	}
}

func TestPruneFinishedJobsRemovesOldestFinishedOnly(t *testing.T) {
	d := NewMaintenanceDomain(nil)

	base := time.Now().UTC()

	// Fill beyond the limit with finished jobs, tracking oldest and newest.
	var oldestID, newestID string
	for i := 0; i < maxMaintenanceJobs+5; i++ {
		id := "finished-" + time.Duration(i).String()
		if i == 0 {
			oldestID = id
		}
		newestID = id
		entry := newJobEntry(id, model.MaintenanceJobStatusSucceeded, base.Add(time.Duration(i)*time.Millisecond))
		d.jobs[entry.job.ID] = entry
	}
	running := newJobEntry("running-1", model.MaintenanceJobStatusRunning, base.Add(time.Hour))
	pending := newJobEntry("pending-1", model.MaintenanceJobStatusPending, base.Add(time.Hour))
	d.jobs[running.job.ID] = running
	d.jobs[pending.job.ID] = pending

	require.Greater(t, len(d.jobs), maxMaintenanceJobs)

	d.pruneFinishedJobs()

	require.Len(t, d.jobs, maxMaintenanceJobs)

	// In-flight jobs must survive regardless of age.
	_, ok := d.jobs[running.job.ID]
	require.True(t, ok, "running job must never be pruned")
	_, ok = d.jobs[pending.job.ID]
	require.True(t, ok, "pending job must never be pruned")

	// The oldest finished job is pruned, the newest is retained.
	_, ok = d.jobs[oldestID]
	require.False(t, ok, "oldest finished job should be pruned")
	_, ok = d.jobs[newestID]
	require.True(t, ok, "newest finished job should be retained")
}

func TestPruneFinishedJobsNoopUnderLimit(t *testing.T) {
	d := NewMaintenanceDomain(nil)
	entry := newJobEntry("only-job", model.MaintenanceJobStatusFailed, time.Now().UTC())
	d.jobs[entry.job.ID] = entry

	d.pruneFinishedJobs()

	require.Len(t, d.jobs, 1)
	_, ok := d.jobs["only-job"]
	require.True(t, ok)
}
