package domains

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/go-shiori/shiori/internal/core"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/gofrs/uuid/v5"
)

// maxMaintenanceJobs bounds the in-memory job registry. When the limit is
// reached the oldest finished jobs are pruned first; in-flight jobs are never
// removed while they can still be coalesced or queried.
const maxMaintenanceJobs = 1000

// MaintenanceDomain implements the restricted bookmark maintenance actions.
//
// The action set is fixed (see model.MaintenanceAction): callers can never
// pass arbitrary commands or file paths. All file paths are derived
// server-side from the validated numeric bookmark ID via model.Get*Path.
//
// A concurrent, in-memory job registry gives every request a queryable
// status/error record and coalesces identical in-flight requests: a second
// request targeting the same bookmark with the same action while the first
// is still pending or running receives the very same job instead of a new
// execution.
type MaintenanceDomain struct {
	deps model.Dependencies

	mu   sync.Mutex
	jobs map[string]*maintenanceJobEntry
}

type maintenanceJobEntry struct {
	mu sync.RWMutex

	job model.MaintenanceJob
}

func (e *maintenanceJobEntry) snapshot() model.MaintenanceJob {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.job
}

func NewMaintenanceDomain(deps model.Dependencies) *MaintenanceDomain {
	return &MaintenanceDomain{
		deps: deps,
		jobs: make(map[string]*maintenanceJobEntry),
	}
}

// Enqueue validates the request and returns the job handling it. When an
// identical request (same bookmark ID, same action) is already pending or
// running, that in-flight job is returned unchanged so duplicate requests
// are merged into a single execution. Finished jobs are never reused: a new
// request always starts a fresh job.
//
// The bookmark must exist before any job is created, which is the ownership
// check performed at request time. HTTP-level authorization (admin only) is
// enforced separately by the handler middleware.
func (d *MaintenanceDomain) Enqueue(ctx context.Context, bookmarkID int, action model.MaintenanceAction) (model.MaintenanceJob, error) {
	if bookmarkID <= 0 {
		return model.MaintenanceJob{}, model.ErrBookmarkInvalidID
	}

	if !action.IsValid() {
		return model.MaintenanceJob{}, fmt.Errorf("%w: %q", model.ErrInvalidMaintenanceAction, action)
	}

	// Confirm the bookmark exists (and load its current state) before
	// accepting the job.
	bookmark, err := d.deps.Domains().Bookmarks().GetBookmark(ctx, model.DBID(bookmarkID))
	if err != nil {
		return model.MaintenanceJob{}, err
	}

	now := time.Now().UTC()

	d.mu.Lock()
	defer d.mu.Unlock()

	// Merge identical in-flight requests.
	for _, entry := range d.jobs {
		snap := entry.snapshot()
		if snap.BookmarkID == bookmarkID && snap.Action == action && !snap.Status.IsFinal() {
			return snap, nil
		}
	}

	jobID, err := uuid.NewV4()
	if err != nil {
		return model.MaintenanceJob{}, fmt.Errorf("failed to create job id: %w", err)
	}

	entry := &maintenanceJobEntry{
		job: model.MaintenanceJob{
			ID:         jobID.String(),
			BookmarkID: bookmarkID,
			Action:     action,
			Status:     model.MaintenanceJobStatusPending,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	}
	d.jobs[entry.job.ID] = entry
	d.pruneFinishedJobs()

	go d.run(entry, *bookmark)

	return entry.snapshot(), nil
}

// pruneFinishedJobs keeps the registry bounded by deleting the oldest
// finished jobs. It must be called with d.mu held. In-flight jobs are never
// pruned, so coalescing and status queries keep working for them.
func (d *MaintenanceDomain) pruneFinishedJobs() {
	if len(d.jobs) <= maxMaintenanceJobs {
		return
	}

	finished := make([]*maintenanceJobEntry, 0, len(d.jobs))
	for _, entry := range d.jobs {
		snap := entry.snapshot()
		if snap.Status.IsFinal() {
			finished = append(finished, entry)
		}
	}

	sort.Slice(finished, func(i, j int) bool {
		return finished[i].snapshot().UpdatedAt.Before(finished[j].snapshot().UpdatedAt)
	})

	excess := len(d.jobs) - maxMaintenanceJobs
	for i := 0; i < excess && i < len(finished); i++ {
		delete(d.jobs, finished[i].snapshot().ID)
	}
}

// GetJob returns a snapshot of the job with the given ID.
func (d *MaintenanceDomain) GetJob(_ context.Context, jobID string) (model.MaintenanceJob, error) {
	d.mu.Lock()
	entry, ok := d.jobs[jobID]
	d.mu.Unlock()

	if !ok {
		return model.MaintenanceJob{}, model.ErrMaintenanceJobNotFound
	}

	return entry.snapshot(), nil
}

func (d *MaintenanceDomain) run(entry *maintenanceJobEntry, bookmark model.BookmarkDTO) {
	d.update(entry, func(job *model.MaintenanceJob) {
		job.Status = model.MaintenanceJobStatusRunning
		job.UpdatedAt = time.Now().UTC()
	})

	var err error
	switch entry.snapshot().Action {
	case model.MaintenanceActionRebuildReadable:
		err = d.rebuildReadable(context.Background(), bookmark)
	case model.MaintenanceActionClearArchive:
		err = d.clearArchive(context.Background(), bookmark)
	default:
		err = fmt.Errorf("%w: %q", model.ErrInvalidMaintenanceAction, entry.snapshot().Action)
	}

	d.update(entry, func(job *model.MaintenanceJob) {
		job.UpdatedAt = time.Now().UTC()
		if err != nil {
			job.Status = model.MaintenanceJobStatusFailed
			job.Error = err.Error()
			return
		}
		job.Status = model.MaintenanceJobStatusSucceeded
		job.Error = ""
	})
}

func (d *MaintenanceDomain) update(entry *maintenanceJobEntry, mutate func(*model.MaintenanceJob)) {
	entry.mu.Lock()
	defer entry.mu.Unlock()
	mutate(&entry.job)
}

// rebuildReadable regenerates only the readable content of a bookmark.
//
// The page is downloaded and parsed entirely in memory first; nothing is
// written until extraction succeeds, so a download or parsing failure leaves
// the previously stored content untouched.
func (d *MaintenanceDomain) rebuildReadable(ctx context.Context, bookmark model.BookmarkDTO) error {
	result, _, err := core.ExtractReadable(bookmark)
	if err != nil {
		return err
	}

	// Re-read the current bookmark so we preserve every field we do not own
	// (tags, URL, visibility, timestamps handling inside SaveBookmarks).
	current, err := d.deps.Domains().Bookmarks().GetBookmark(ctx, model.DBID(bookmark.ID))
	if err != nil {
		return fmt.Errorf("failed to reload bookmark: %w", err)
	}

	current.Author = result.Author
	current.Excerpt = result.Excerpt
	current.Content = result.Content
	current.HTML = result.HTML
	current.HasContent = result.Content != ""
	// Force the persistence layer to refresh modified_at.
	current.ModifiedAt = ""
	// This action never touches archives, thumbnails or ebooks.
	current.CreateArchive = false
	current.CreateEbook = false

	saved, err := d.deps.Database().SaveBookmarks(ctx, false, *current)
	if err != nil {
		return fmt.Errorf("failed to save readable content: %w", err)
	}
	if len(saved) != 1 || saved[0].ID != bookmark.ID {
		return fmt.Errorf("unexpected result saving readable content for bookmark %d", bookmark.ID)
	}

	return nil
}

// clearArchive removes only the offline archive file of a bookmark.
//
// The target path is derived solely from the numeric bookmark ID, never
// from client input. A missing archive is reported as an error instead of a
// successful no-op, so the API can never claim work that did not happen.
func (d *MaintenanceDomain) clearArchive(ctx context.Context, bookmark model.BookmarkDTO) error {
	archivePath := model.GetArchivePath(&bookmark)

	storage := d.deps.Domains().Storage()
	if !storage.FileExists(archivePath) {
		return fmt.Errorf("%w: bookmark %d has no archive", model.ErrArchiveNotFound, bookmark.ID)
	}

	if err := storage.FS().Remove(archivePath); err != nil {
		return fmt.Errorf("failed to remove archive: %w", err)
	}

	if storage.FileExists(archivePath) {
		return fmt.Errorf("archive removal could not be verified for bookmark %d", bookmark.ID)
	}

	return nil
}
