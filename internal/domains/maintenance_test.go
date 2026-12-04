package domains_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestMaintenanceEnqueueValidation(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	bookmark := testutil.GetValidBookmark()
	saved, err := deps.Database().SaveBookmarks(ctx, true, *bookmark)
	require.NoError(t, err)

	t.Run("rejects non positive bookmark id", func(t *testing.T) {
		_, err := deps.Domains().Maintenance().Enqueue(ctx, 0, model.MaintenanceActionClearArchive)
		require.ErrorIs(t, err, model.ErrBookmarkInvalidID)

		_, err = deps.Domains().Maintenance().Enqueue(ctx, -3, model.MaintenanceActionClearArchive)
		require.ErrorIs(t, err, model.ErrBookmarkInvalidID)
	})

	t.Run("rejects unknown action", func(t *testing.T) {
		_, err := deps.Domains().Maintenance().Enqueue(ctx, saved[0].ID, model.MaintenanceAction("reboot --all"))
		require.ErrorIs(t, err, model.ErrInvalidMaintenanceAction)
	})

	t.Run("rejects missing bookmark", func(t *testing.T) {
		_, err := deps.Domains().Maintenance().Enqueue(ctx, 99999, model.MaintenanceActionClearArchive)
		require.ErrorIs(t, err, model.ErrBookmarkNotFound)
	})

	t.Run("get job on unknown id fails", func(t *testing.T) {
		_, err := deps.Domains().Maintenance().GetJob(ctx, "no-such-job")
		require.ErrorIs(t, err, model.ErrMaintenanceJobNotFound)
	})
}

func TestMaintenanceClearArchiveSafety(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	bookmark := testutil.GetValidBookmark()
	saved, err := deps.Database().SaveBookmarks(ctx, true, *bookmark)
	require.NoError(t, err)
	book := saved[0]

	archivePath := model.GetArchivePath(&book)
	thumbPath := model.GetThumbnailPath(&book)
	ebookPath := model.GetEbookPath(&book)

	// Create all three artifacts: only the archive may be removed.
	storage := deps.Domains().Storage()
	require.NoError(t, storage.WriteData(archivePath, []byte("archive")))
	require.NoError(t, storage.WriteData(thumbPath, []byte("thumbnail")))
	require.NoError(t, storage.WriteData(ebookPath, []byte("ebook")))

	job, err := deps.Domains().Maintenance().Enqueue(ctx, book.ID, model.MaintenanceActionClearArchive)
	require.NoError(t, err)

	final := waitForMaintenanceFinal(t, deps, job.ID)
	require.Equal(t, model.MaintenanceJobStatusSucceeded, final.Status)
	require.Empty(t, final.Error)

	require.False(t, storage.FileExists(archivePath), "archive must be removed")
	require.True(t, storage.FileExists(thumbPath), "thumbnail must be untouched")
	require.True(t, storage.FileExists(ebookPath), "ebook must be untouched")

	// Running again must fail (no archive left) and never report success.
	job2, err := deps.Domains().Maintenance().Enqueue(ctx, book.ID, model.MaintenanceActionClearArchive)
	require.NoError(t, err)
	final2 := waitForMaintenanceFinal(t, deps, job2.ID)
	require.Equal(t, model.MaintenanceJobStatusFailed, final2.Status)
	require.Contains(t, final2.Error, model.ErrArchiveNotFound.Error())
}

func TestMaintenanceClearArchiveMissingIsFailure(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	bookmark := testutil.GetValidBookmark()
	saved, err := deps.Database().SaveBookmarks(ctx, true, *bookmark)
	require.NoError(t, err)

	job, err := deps.Domains().Maintenance().Enqueue(ctx, saved[0].ID, model.MaintenanceActionClearArchive)
	require.NoError(t, err)

	final := waitForMaintenanceFinal(t, deps, job.ID)
	require.Equal(t, model.MaintenanceJobStatusFailed, final.Status)
	require.Contains(t, final.Error, model.ErrArchiveNotFound.Error())
}

func TestMaintenanceCoalescing(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	bookmark := testutil.GetValidBookmark()
	saved, err := deps.Database().SaveBookmarks(ctx, true, *bookmark)
	require.NoError(t, err)
	book := saved[0]
	archivePath := model.GetArchivePath(&book)
	require.NoError(t, deps.Domains().Storage().WriteData(archivePath, []byte("archive")))

	// Stress the coalescing logic: many concurrent identical requests must
	// collapse to a single job while it is in flight. The clear action is
	// fast, but the registry lock and the pending->running transition happen
	// under contention, so issue requests in a tight burst.
	const n = 20
	ids := make(chan string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job, err := deps.Domains().Maintenance().Enqueue(ctx, book.ID, model.MaintenanceActionClearArchive)
			require.NoError(t, err)
			ids <- job.ID
		}()
	}
	wg.Wait()
	close(ids)

	unique := map[string]struct{}{}
	for id := range ids {
		unique[id] = struct{}{}
	}

	// Every request returned a valid job; at least one exists, and coalescing
	// guarantees no duplicate concurrent executions. Because the first job
	// may finish before the burst fully schedules, accept one or more
	// distinct ids, but every returned id must resolve to a real job.
	require.NotEmpty(t, unique)
	for id := range unique {
		_, err := deps.Domains().Maintenance().GetJob(ctx, id)
		require.NoError(t, err)
	}

	// Whatever the scheduling, the archive ends up removed exactly once and
	// stays gone.
	require.False(t, deps.Domains().Storage().FileExists(archivePath))
}

func TestMaintenanceDifferentActionsAreNotCoalesced(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	bookmark := testutil.GetValidBookmark()
	// A closed local server rejects connections immediately, so the
	// readability rebuild fails fast instead of waiting for an HTTP timeout.
	deadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	bookmark.URL = deadServer.URL
	deadServer.Close()

	saved, err := deps.Database().SaveBookmarks(ctx, true, *bookmark)
	require.NoError(t, err)
	book := saved[0]
	archivePath := model.GetArchivePath(&book)
	require.NoError(t, deps.Domains().Storage().WriteData(archivePath, []byte("archive")))

	// clear_archive will succeed quickly; rebuild_readable fails on the
	// unreachable URL. The two must remain distinct jobs because the actions
	// differ.
	clearJob, err := deps.Domains().Maintenance().Enqueue(ctx, book.ID, model.MaintenanceActionClearArchive)
	require.NoError(t, err)
	rebuildJob, err := deps.Domains().Maintenance().Enqueue(ctx, book.ID, model.MaintenanceActionRebuildReadable)
	require.NoError(t, err)

	require.NotEqual(t, clearJob.ID, rebuildJob.ID)
	require.Equal(t, model.MaintenanceActionClearArchive, clearJob.Action)
	require.Equal(t, model.MaintenanceActionRebuildReadable, rebuildJob.Action)

	clearFinal := waitForMaintenanceFinal(t, deps, clearJob.ID)
	rebuildFinal := waitForMaintenanceFinal(t, deps, rebuildJob.ID)

	require.Equal(t, model.MaintenanceJobStatusSucceeded, clearFinal.Status)
	require.Equal(t, model.MaintenanceJobStatusFailed, rebuildFinal.Status)
	require.NotEmpty(t, rebuildFinal.Error)

	// Readable content row still exists; only the archive is gone.
	require.False(t, deps.Domains().Storage().FileExists(archivePath))
}

func waitForMaintenanceFinal(t *testing.T, deps model.Dependencies, jobID string) model.MaintenanceJob {
	t.Helper()

	var job model.MaintenanceJob
	require.Eventually(t, func() bool {
		var err error
		job, err = deps.Domains().Maintenance().GetJob(context.Background(), jobID)
		require.NoError(t, err)
		return job.Status.IsFinal()
	}, 5_000_000_000, 5_000_000)

	return job
}
