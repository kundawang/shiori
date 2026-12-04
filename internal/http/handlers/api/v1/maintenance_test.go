package api_v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// newHTMLFixtureServer serves an HTML page whose body can be swapped at
// runtime. The returned replace function changes the served HTML; the server
// is closed automatically at the end of the test.
func newHTMLFixtureServer(t *testing.T, initialHTML string) (*httptest.Server, func(string)) {
	t.Helper()

	var (
		mu   sync.Mutex
		html = initialHTML
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body := html
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	return server, func(newHTML string) {
		mu.Lock()
		html = newHTML
		mu.Unlock()
	}
}

// newDeadServer returns the URL of an HTTP server that has already been
// closed, so any request to it fails at the transport level.
func newDeadServer(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()
	return url
}

func decodeMaintenanceJob(t *testing.T, w *httptest.ResponseRecorder) model.MaintenanceJob {
	t.Helper()

	// PerformRequest invokes the handler directly, so the body is the raw
	// JSON job object.
	var job model.MaintenanceJob
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &job))
	return job
}

func TestHandleBookmarkMaintenanceAuthAndValidation(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()

	t.Run("requires authentication", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenance,
			http.MethodPost,
			"/api/v1/bookmarks/1/maintenance",
			testutil.WithRequestPathValue("id", "1"),
			testutil.WithBody(`{"action":"rebuild_readable"}`),
		)
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("non admin user is forbidden", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenance,
			http.MethodPost,
			"/api/v1/bookmarks/1/maintenance",
			testutil.WithFakeUser(),
			testutil.WithRequestPathValue("id", "1"),
			testutil.WithBody(`{"action":"rebuild_readable"}`),
		)
		require.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("invalid bookmark id", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenance,
			http.MethodPost,
			"/api/v1/bookmarks/abc/maintenance",
			testutil.WithFakeAdmin(),
			testutil.WithRequestPathValue("id", "abc"),
			testutil.WithBody(`{"action":"rebuild_readable"}`),
		)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("zero and negative bookmark ids are rejected", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		for _, id := range []string{"0", "-7"} {
			w := testutil.PerformRequest(
				deps,
				HandleBookmarkMaintenance,
				http.MethodPost,
				"/api/v1/bookmarks/"+id+"/maintenance",
				testutil.WithFakeAdmin(),
				testutil.WithRequestPathValue("id", id),
				testutil.WithBody(`{"action":"rebuild_readable"}`),
			)
			require.Equal(t, http.StatusBadRequest, w.Code)
		}
	})

	t.Run("invalid json payload", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenance,
			http.MethodPost,
			"/api/v1/bookmarks/1/maintenance",
			testutil.WithFakeAdmin(),
			testutil.WithRequestPathValue("id", "1"),
			testutil.WithBody("not-json"),
		)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("unknown action is rejected - no arbitrary commands allowed", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenance,
			http.MethodPost,
			"/api/v1/bookmarks/1/maintenance",
			testutil.WithFakeAdmin(),
			testutil.WithRequestPathValue("id", "1"),
			testutil.WithBody(`{"action":"rm -rf /"}`),
		)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("bookmark not found", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenance,
			http.MethodPost,
			"/api/v1/bookmarks/999/maintenance",
			testutil.WithFakeAdmin(),
			testutil.WithRequestPathValue("id", "999"),
			testutil.WithBody(`{"action":"clear_archive"}`),
		)
		require.Equal(t, http.StatusNotFound, w.Code)
	})
}

func TestHandleBookmarkMaintenanceJobLookup(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()

	t.Run("requires authentication", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenanceJob,
			http.MethodGet,
			"/api/v1/bookmarks/maintenance/jobs/missing",
			testutil.WithRequestPathValue("jobId", "missing"),
		)
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("non admin user is forbidden", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenanceJob,
			http.MethodGet,
			"/api/v1/bookmarks/maintenance/jobs/missing",
			testutil.WithFakeUser(),
			testutil.WithRequestPathValue("jobId", "missing"),
		)
		require.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("unknown job returns 404", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		w := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenanceJob,
			http.MethodGet,
			"/api/v1/bookmarks/maintenance/jobs/does-not-exist",
			testutil.WithFakeAdmin(),
			testutil.WithRequestPathValue("jobId", "does-not-exist"),
		)
		require.Equal(t, http.StatusNotFound, w.Code)
	})
}

// waitForFinalJob polls the in-process domain until the job reaches a final
// state, failing the test if it never does.
func waitForFinalJob(t *testing.T, deps model.Dependencies, jobID string) model.MaintenanceJob {
	t.Helper()

	var job model.MaintenanceJob
	require.Eventually(t, func() bool {
		var err error
		job, err = deps.Domains().Maintenance().GetJob(context.Background(), jobID)
		require.NoError(t, err)
		return job.Status.IsFinal()
	}, 5_000_000_000, 5_000_000, "job %s never reached a final state", jobID)

	return job
}

func TestMaintenanceRebuildReadableLifecycle(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()

	// The paragraph must be long enough to pass readability.Check (a single
	// text node above ~540 chars) so the rebuild produces text content.
	longPara := "<p>" + strings.Repeat(
		"Lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. ",
		8) + "This is the original readable content.</p>"
	firstHTML := `<html><head><title>Original article</title></head>
		<body><article><h1>Original article</h1>` + longPara + `</article></body></html>`

	server, _ := newHTMLFixtureServer(t, firstHTML)

	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	bookmark := testutil.GetValidBookmark()
	bookmark.URL = server.URL
	bookmark.Content = "stored original content"
	bookmark.HTML = "<p>stored original content</p>"
	bookmark.Title = "Stored title"
	saved, err := deps.Database().SaveBookmarks(ctx, true, *bookmark)
	require.NoError(t, err)
	bookmarkID := saved[0].ID

	enqueue := func(action model.MaintenanceAction) *httptest.ResponseRecorder {
		return testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenance,
			http.MethodPost,
			"/api/v1/bookmarks/"+strconv.Itoa(bookmarkID)+"/maintenance",
			testutil.WithFakeAdmin(),
			testutil.WithRequestPathValue("id", strconv.Itoa(bookmarkID)),
			testutil.WithBody(`{"action":"`+string(action)+`"}`),
		)
	}

	t.Run("accepted request returns a queryable job that succeeds", func(t *testing.T) {
		w := enqueue(model.MaintenanceActionRebuildReadable)
		require.Equal(t, http.StatusAccepted, w.Code)

		job := decodeMaintenanceJob(t, w)
		require.NotEmpty(t, job.ID)
		require.Equal(t, bookmarkID, job.BookmarkID)
		require.Equal(t, model.MaintenanceActionRebuildReadable, job.Action)
		require.Contains(t, []model.MaintenanceJobStatus{
			model.MaintenanceJobStatusPending,
			model.MaintenanceJobStatusRunning,
			model.MaintenanceJobStatusSucceeded,
		}, job.Status)

		final := waitForFinalJob(t, deps, job.ID)
		require.Equal(t, model.MaintenanceJobStatusSucceeded, final.Status)
		require.Empty(t, final.Error)

		// The job must be retrievable through the HTTP status endpoint too.
		wStatus := testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenanceJob,
			http.MethodGet,
			"/api/v1/bookmarks/maintenance/jobs/"+job.ID,
			testutil.WithFakeAdmin(),
			testutil.WithRequestPathValue("jobId", job.ID),
		)
		require.Equal(t, http.StatusOK, wStatus.Code)
		statusJob := decodeMaintenanceJob(t, wStatus)
		require.Equal(t, model.MaintenanceJobStatusSucceeded, statusJob.Status)

		// Readable content was rebuilt from the fixture server.
		reloaded, exists, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		require.True(t, exists)
		require.Contains(t, reloaded.Content, "original readable content")
		require.True(t, reloaded.HasContent)
	})

	t.Run("generation failure keeps original content and reports failed status", func(t *testing.T) {
		// Point the bookmark at a server that is already closed, so the
		// download fails at the transport level with no retry success.
		deadURL := newDeadServer(t)
		reloaded, exists, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		require.True(t, exists)
		reloaded.URL = deadURL
		_, err = deps.Database().SaveBookmarks(ctx, false, reloaded)
		require.NoError(t, err)

		before, _, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)

		w := enqueue(model.MaintenanceActionRebuildReadable)
		require.Equal(t, http.StatusAccepted, w.Code)
		job := decodeMaintenanceJob(t, w)

		final := waitForFinalJob(t, deps, job.ID)
		require.Equal(t, model.MaintenanceJobStatusFailed, final.Status)
		require.NotEmpty(t, final.Error)
		require.Contains(t, final.Error, "failed to download bookmark")

		// The previously stored readable content must be untouched.
		after, exists, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		require.True(t, exists)
		require.Equal(t, before.Content, after.Content)
		require.Equal(t, before.HTML, after.HTML)
		require.Equal(t, before.HasContent, after.HasContent)
	})

	t.Run("two identical in-flight requests are merged into one job", func(t *testing.T) {
		// A slow page keeps the first job running long enough for the second
		// request to arrive.
		block := make(chan struct{})
		var closeBlock sync.Once
		release := func() { closeBlock.Do(func() { close(block) }) }
		slowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-block
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(firstHTML))
		}))
		t.Cleanup(slowServer.Close)
		t.Cleanup(release)

		reloaded, _, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		reloaded.URL = slowServer.URL
		_, err = deps.Database().SaveBookmarks(ctx, false, reloaded)
		require.NoError(t, err)

		w1 := enqueue(model.MaintenanceActionRebuildReadable)
		require.Equal(t, http.StatusAccepted, w1.Code)
		job1 := decodeMaintenanceJob(t, w1)

		// Give the goroutine time to enter the running state.
		require.Eventually(t, func() bool {
			j, err := deps.Domains().Maintenance().GetJob(ctx, job1.ID)
			require.NoError(t, err)
			return j.Status == model.MaintenanceJobStatusRunning
		}, 5_000_000_000, 5_000_000)

		w2 := enqueue(model.MaintenanceActionRebuildReadable)
		require.Equal(t, http.StatusAccepted, w2.Code)
		job2 := decodeMaintenanceJob(t, w2)

		// Duplicate request must return the exact same job, not a new one.
		require.Equal(t, job1.ID, job2.ID)

		release()
		final := waitForFinalJob(t, deps, job1.ID)
		require.Equal(t, model.MaintenanceJobStatusSucceeded, final.Status)
	})

	t.Run("consecutive identical requests after completion create separate jobs", func(t *testing.T) {
		// Repoint back at the healthy fixture server.
		reloaded, _, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		reloaded.URL = server.URL
		_, err = deps.Database().SaveBookmarks(ctx, false, reloaded)
		require.NoError(t, err)

		w1 := enqueue(model.MaintenanceActionRebuildReadable)
		require.Equal(t, http.StatusAccepted, w1.Code)
		job1 := decodeMaintenanceJob(t, w1)
		final1 := waitForFinalJob(t, deps, job1.ID)

		w2 := enqueue(model.MaintenanceActionRebuildReadable)
		require.Equal(t, http.StatusAccepted, w2.Code)
		job2 := decodeMaintenanceJob(t, w2)
		final2 := waitForFinalJob(t, deps, job2.ID)

		require.NotEqual(t, job1.ID, job2.ID)
		require.Equal(t, model.MaintenanceJobStatusSucceeded, final1.Status)
		require.Equal(t, model.MaintenanceJobStatusSucceeded, final2.Status)

		// Final content reflects the latest successful rebuild.
		final, _, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		require.Contains(t, final.Content, "original readable content")
	})
}

func TestMaintenanceClearArchiveLifecycle(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()

	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	bookmark := testutil.GetValidBookmark()
	saved, err := deps.Database().SaveBookmarks(ctx, true, *bookmark)
	require.NoError(t, err)
	bookmarkID := saved[0].ID
	archivePath := model.GetArchivePath(&saved[0])

	// Simulate an existing offline archive file written through storage.
	require.NoError(t, deps.Domains().Storage().WriteData(archivePath, []byte("warc-archive-bytes")))
	require.True(t, deps.Domains().Storage().FileExists(archivePath))

	enqueueClearArchive := func() *httptest.ResponseRecorder {
		return testutil.PerformRequest(
			deps,
			HandleBookmarkMaintenance,
			http.MethodPost,
			"/api/v1/bookmarks/"+strconv.Itoa(bookmarkID)+"/maintenance",
			testutil.WithFakeAdmin(),
			testutil.WithRequestPathValue("id", strconv.Itoa(bookmarkID)),
			testutil.WithBody(`{"action":"clear_archive"}`),
		)
	}

	t.Run("clear archive removes only the archive file and reports success", func(t *testing.T) {
		w := enqueueClearArchive()
		require.Equal(t, http.StatusAccepted, w.Code)
		job := decodeMaintenanceJob(t, w)
		require.Equal(t, model.MaintenanceActionClearArchive, job.Action)

		final := waitForFinalJob(t, deps, job.ID)
		require.Equal(t, model.MaintenanceJobStatusSucceeded, final.Status)

		require.False(t, deps.Domains().Storage().FileExists(archivePath))

		// The readable content row must still exist (archive cleanup does not
		// touch content).
		reloaded, exists, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		require.True(t, exists)
		require.Equal(t, bookmarkID, reloaded.ID)
	})

	t.Run("clearing a missing archive fails without falsely reporting success", func(t *testing.T) {
		require.False(t, deps.Domains().Storage().FileExists(archivePath))

		w := enqueueClearArchive()
		require.Equal(t, http.StatusAccepted, w.Code)
		job := decodeMaintenanceJob(t, w)

		final := waitForFinalJob(t, deps, job.ID)
		require.Equal(t, model.MaintenanceJobStatusFailed, final.Status)
		require.Contains(t, final.Error, model.ErrArchiveNotFound.Error())
	})

	t.Run("consecutive identical clear requests after completion are not merged", func(t *testing.T) {
		// Recreate the archive.
		require.NoError(t, deps.Domains().Storage().WriteData(archivePath, []byte("warc-archive-bytes")))

		// File removal is synchronous and fast, so the HTTP path cannot
		// reliably catch an in-flight window. The registry contract still
		// holds: after the first job finishes, a second identical request
		// creates a new job that fails (archive now gone), proving no stale
		// success is ever reported.
		w1 := enqueueClearArchive()
		job1 := decodeMaintenanceJob(t, w1)
		final1 := waitForFinalJob(t, deps, job1.ID)
		require.Equal(t, model.MaintenanceJobStatusSucceeded, final1.Status)

		w2 := enqueueClearArchive()
		job2 := decodeMaintenanceJob(t, w2)
		final2 := waitForFinalJob(t, deps, job2.ID)
		require.Equal(t, model.MaintenanceJobStatusFailed, final2.Status)
		require.NotEqual(t, job1.ID, job2.ID)
		require.False(t, deps.Domains().Storage().FileExists(archivePath))
	})
}
