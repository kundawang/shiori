package domains_test

import (
	"context"
	"testing"

	"github.com/go-shiori/shiori/internal/domains"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createThreeBookmarks creates the three bookmarks used across the
// availability tests:
//   - ID 1: archive and ebook files actually present in storage.
//   - ID 2: no files in storage (simulates files lost outside shiori).
//   - ID 3: no files in storage (simulates a failed generation).
func createThreeBookmarks(t *testing.T, ctx context.Context, deps model.Dependencies) (existing, lost, failed model.BookmarkDTO) {
	t.Helper()

	bookmarks, err := deps.Database().SaveBookmarks(ctx, true,
		model.BookmarkDTO{URL: "https://example.com/one", Title: "One"},
		model.BookmarkDTO{URL: "https://example.com/two", Title: "Two"},
		model.BookmarkDTO{URL: "https://example.com/three", Title: "Three"},
	)
	require.NoError(t, err)
	require.Len(t, bookmarks, 3)

	existing, lost, failed = bookmarks[0], bookmarks[1], bookmarks[2]

	storage := deps.Domains().Storage()
	require.NoError(t, storage.WriteData(model.GetArchivePath(&existing), []byte("warc-data")))
	require.NoError(t, storage.WriteData(model.GetEbookPath(&existing), []byte("epub-data")))

	return existing, lost, failed
}

// TestAvailabilityBackfillAfterMigration verifies the migration produced the
// persisted columns and that the one-time storage backfill (the equivalent of
// what the startup hook runs after upgrading an old library) fills them from
// the actual files, including stale flags that disagree with storage.
func TestAvailabilityBackfillAfterMigration(t *testing.T) {
	fs := afero.NewMemMapFs()
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, fs))
	bookmarkDomain := domains.NewBookmarksDomain(deps)

	// The marker migration must have run on the fresh schema.
	backfilled, err := deps.Database().IsBookmarkAvailabilityBackfilled(ctx)
	require.NoError(t, err)
	require.False(t, backfilled)

	existing, lost, failed := createThreeBookmarks(t, ctx, deps)

	// Simulate an upgraded database whose flags are wrong: bookmark 2 claims
	// to have an archive/ebook even though its files were lost, while bookmark
	// 1 has files but still carries the old default (false) flags.
	require.NoError(t, deps.Database().UpdateBookmarkAvailability(ctx, lost.ID, true, true))
	stored, err := deps.Database().GetBookmarks(ctx, model.DBGetBookmarksOptions{})
	require.NoError(t, err)
	require.Len(t, stored, 3)
	assert.False(t, stored[0].HasArchive, "flags default to false before backfill")
	assert.True(t, stored[1].HasArchive, "stale true flag present before backfill")

	// Run the backfill exactly as the startup hook would.
	require.NoError(t, bookmarkDomain.ReconcileBookmarkAvailability(ctx, 2))
	require.NoError(t, deps.Database().SetBookmarkAvailabilityBackfilled(ctx))

	backfilled, err = deps.Database().IsBookmarkAvailabilityBackfilled(ctx)
	require.NoError(t, err)
	require.True(t, backfilled)

	stored, err = deps.Database().GetBookmarks(ctx, model.DBGetBookmarksOptions{})
	require.NoError(t, err)
	require.Len(t, stored, 3)

	flags := map[int]model.BookmarkDTO{}
	for _, b := range stored {
		flags[b.ID] = b
	}

	// Existing files -> flags flipped on.
	assert.True(t, flags[existing.ID].HasArchive, "existing archive backfilled")
	assert.True(t, flags[existing.ID].HasEbook, "existing ebook backfilled")
	// Lost files -> stale flags corrected to false.
	assert.False(t, flags[lost.ID].HasArchive, "lost archive flag corrected")
	assert.False(t, flags[lost.ID].HasEbook, "lost ebook flag corrected")
	// Failed generation / never created -> stay false.
	assert.False(t, flags[failed.ID].HasArchive)
	assert.False(t, flags[failed.ID].HasEbook)

	// Running the reconcile again is a no-op (idempotent, no writes needed).
	require.NoError(t, bookmarkDomain.ReconcileBookmarkAvailability(ctx, 100))
}

// TestAvailabilityListUsesPersistedFlags verifies the listing path serves the
// persisted flags without touching storage, so it stays fast on slow storage
// and a stale flag is returned as stored until self-healed.
func TestAvailabilityListUsesPersistedFlags(t *testing.T) {
	fs := afero.NewMemMapFs()
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, fs))
	bookmarkDomain := domains.NewBookmarksDomain(deps)

	existing, lost, _ := createThreeBookmarks(t, ctx, deps)
	require.NoError(t, bookmarkDomain.ReconcileBookmarkAvailability(ctx, 100))

	// Replace the storage with an empty one: listing must still succeed and
	// return the persisted flags (no per-bookmark storage calls, hence no
	// error), proving the list does not stat files.
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, afero.NewMemMapFs()))

	listed, err := bookmarkDomain.GetBookmarks(ctx, []int{existing.ID, lost.ID})
	require.NoError(t, err)
	require.Len(t, listed, 2)

	flags := map[int]model.BookmarkDTO{}
	for _, b := range listed {
		flags[b.ID] = b
	}
	assert.True(t, flags[existing.ID].HasArchive, "list returns persisted archive flag")
	assert.True(t, flags[existing.ID].HasEbook, "list returns persisted ebook flag")
	assert.False(t, flags[lost.ID].HasArchive)
	assert.False(t, flags[lost.ID].HasEbook)
}

// TestAvailabilitySyncAndSelfHeal verifies SyncBookmarkAvailability and the
// self-healing in GetBookmark correct stale state after a file disappears.
func TestAvailabilitySyncAndSelfHeal(t *testing.T) {
	fs := afero.NewMemMapFs()
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, fs))
	bookmarkDomain := domains.NewBookmarksDomain(deps)

	existing, _, _ := createThreeBookmarks(t, ctx, deps)

	synced, err := bookmarkDomain.SyncBookmarkAvailability(ctx, model.DBID(existing.ID))
	require.NoError(t, err)
	assert.True(t, synced.HasArchive)
	assert.True(t, synced.HasEbook)

	// Confirm the state was actually persisted, not just returned.
	stored, ok, err := deps.Database().GetBookmark(ctx, existing.ID, "")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, stored.HasArchive)
	assert.True(t, stored.HasEbook)

	// Lose the archive file outside shiori.
	require.NoError(t, fs.Remove(model.GetArchivePath(&existing)))

	// GetBookmark must detect the discrepancy, self-heal the database and
	// return flags that match what can actually be downloaded.
	got, err := bookmarkDomain.GetBookmark(ctx, model.DBID(existing.ID))
	require.NoError(t, err)
	assert.False(t, got.HasArchive, "stale archive flag self-healed")
	assert.True(t, got.HasEbook, "unaffected ebook flag kept")

	stored, ok, err = deps.Database().GetBookmark(ctx, existing.ID, "")
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, stored.HasArchive, "self-heal persisted to database")
	assert.True(t, stored.HasEbook)

	// Recreate the file and sync again: the flag must come back.
	require.NoError(t, deps.Domains().Storage().WriteData(model.GetArchivePath(&existing), []byte("warc-data")))
	synced, err = bookmarkDomain.SyncBookmarkAvailability(ctx, model.DBID(existing.ID))
	require.NoError(t, err)
	assert.True(t, synced.HasArchive)
	assert.True(t, synced.HasEbook)
}

// TestAvailabilityFailedGenerationKeepsFlagsConsistent verifies a failed cache
// update (here the download fails) cannot leave flags advertising files that
// do not exist.
func TestAvailabilityFailedGenerationKeepsFlagsConsistent(t *testing.T) {
	fs := afero.NewMemMapFs()
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, fs))
	bookmarkDomain := domains.NewBookmarksDomain(deps)

	_, _, failed := createThreeBookmarks(t, ctx, deps)
	failed.URL = "invalid://unreachable-url"
	failed.CreateArchive = true
	failed.CreateEbook = true

	_, err := bookmarkDomain.UpdateBookmarkCache(ctx, failed, true, false)
	require.Error(t, err, "generation must fail for an unreachable URL")

	// The failure path reconciles from storage, which has no files for it.
	stored, ok, err := deps.Database().GetBookmark(ctx, failed.ID, "")
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, stored.HasArchive, "failed generation does not advertise an archive")
	assert.False(t, stored.HasEbook, "failed generation does not advertise an ebook")

	// And storage indeed has nothing to download.
	assert.False(t, deps.Domains().Storage().FileExists(model.GetArchivePath(&failed)))
	assert.False(t, deps.Domains().Storage().FileExists(model.GetEbookPath(&failed)))
}

// TestAvailabilitySuccessfulGenerationPersistsFlags verifies the happy path
// of the domain sync: files produced in storage are reflected in the database
// without relying on the in-memory flags of the processing step.
func TestAvailabilitySuccessfulGenerationPersistsFlags(t *testing.T) {
	fs := afero.NewMemMapFs()
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, fs))
	bookmarkDomain := domains.NewBookmarksDomain(deps)

	existing, _, _ := createThreeBookmarks(t, ctx, deps)

	// Initially no flags; after syncing the produced files they persist.
	synced, err := bookmarkDomain.SyncBookmarkAvailability(ctx, model.DBID(existing.ID))
	require.NoError(t, err)
	require.True(t, synced.HasArchive)
	require.True(t, synced.HasEbook)

	// Remove only the ebook and confirm the flag split stays accurate.
	require.NoError(t, fs.Remove(model.GetEbookPath(&existing)))
	synced, err = bookmarkDomain.SyncBookmarkAvailability(ctx, model.DBID(existing.ID))
	require.NoError(t, err)
	assert.True(t, synced.HasArchive)
	assert.False(t, synced.HasEbook)
}

// TestAvailabilitySyncUnknownBookmark verifies syncing a missing bookmark
// returns the not-found error instead of writing phantom state.
func TestAvailabilitySyncUnknownBookmark(t *testing.T) {
	fs := afero.NewMemMapFs()
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, fs))
	bookmarkDomain := domains.NewBookmarksDomain(deps)

	_, err := bookmarkDomain.SyncBookmarkAvailability(ctx, 9999)
	require.ErrorIs(t, err, model.ErrBookmarkNotFound)
}
