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

// TestAvailabilityEndToEndThreeBookmarks walks the full availability
// lifecycle with the three bookmarks requested for verification:
//
//  1. existing-files bookmark: archive and ebook actually in storage,
//  2. lost-files bookmark: flags advertise files that have disappeared,
//  3. failed-generation bookmark: generation never produced files.
//
// It checks the migration/backfill, the listing (hasArchive/hasEbook) and the
// download consistency (flag matches what storage can actually serve).
func TestAvailabilityEndToEndThreeBookmarks(t *testing.T) {
	fs := afero.NewMemMapFs()
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, fs))
	bookmarkDomain := domains.NewBookmarksDomain(deps)

	// --- Migration sanity: marker column exists and starts unset. ---
	backfilled, err := deps.Database().IsBookmarkAvailabilityBackfilled(ctx)
	require.NoError(t, err)
	require.False(t, backfilled)

	// --- Create the three bookmarks (simulates an upgraded library). ---
	existing, lost, failed := createThreeBookmarks(t, ctx, deps)

	// Bookmark 2 is the "lost files" case: database still claims availability
	// but the storage files are gone.
	require.NoError(t, deps.Database().UpdateBookmarkAvailability(ctx, lost.ID, true, true))
	// Bookmark 3 simulates a failed generation that left no files and no flags.
	require.NoError(t, deps.Database().UpdateBookmarkAvailability(ctx, failed.ID, false, false))

	// --- Backfill (the one-time post-migration step). ---
	require.NoError(t, bookmarkDomain.ReconcileBookmarkAvailability(ctx, 10))
	require.NoError(t, deps.Database().SetBookmarkAvailabilityBackfilled(ctx))

	// --- List: flags must match real files, no storage calls required. ---
	listed, err := deps.Database().GetBookmarks(ctx, model.DBGetBookmarksOptions{
		OrderMethod: model.ByLastAdded,
	})
	require.NoError(t, err)
	require.Len(t, listed, 3)

	byID := map[int]model.BookmarkDTO{}
	for _, b := range listed {
		byID[b.ID] = b
	}

	// 1) Existing files -> both true.
	assert.True(t, byID[existing.ID].HasArchive, "existing: hasArchive true")
	assert.True(t, byID[existing.ID].HasEbook, "existing: hasEbook true")
	// 2) Lost files -> corrected to false.
	assert.False(t, byID[lost.ID].HasArchive, "lost: hasArchive repaired")
	assert.False(t, byID[lost.ID].HasEbook, "lost: hasEbook repaired")
	// 3) Failed generation -> stays false.
	assert.False(t, byID[failed.ID].HasArchive, "failed: hasArchive false")
	assert.False(t, byID[failed.ID].HasEbook, "failed: hasEbook false")

	// --- Download consistency: every flag agrees with storage. ---
	storage := deps.Domains().Storage()
	for id, wantArchive := range map[int]bool{
		existing.ID: true,
		lost.ID:     false,
		failed.ID:   false,
	} {
		b := byID[id]
		assert.Equal(t, wantArchive, storage.FileExists(model.GetArchivePath(&b)),
			"archive download consistency for %d", id)
		assert.Equal(t, b.HasArchive, storage.FileExists(model.GetArchivePath(&b)),
			"hasArchive equals downloadable archive for %d", id)
		assert.Equal(t, b.HasEbook, storage.FileExists(model.GetEbookPath(&b)),
			"hasEbook equals downloadable ebook for %d", id)
	}

	// --- Self-heal after losing a previously good file. ---
	require.NoError(t, fs.Remove(model.GetArchivePath(&existing)))
	got, err := bookmarkDomain.GetBookmark(ctx, model.DBID(existing.ID))
	require.NoError(t, err)
	assert.False(t, got.HasArchive, "lost archive self-healed on read")
	assert.True(t, got.HasEbook, "ebook unaffected")
	assert.False(t, storage.FileExists(model.GetArchivePath(got)),
		"flag and download result still agree after self-heal")

	// --- Re-generation restores the flag without any client-supplied state. ---
	require.NoError(t, storage.WriteData(model.GetArchivePath(got), []byte("rebuilt")))
	synced, err := bookmarkDomain.SyncBookmarkAvailability(ctx, model.DBID(existing.ID))
	require.NoError(t, err)
	assert.True(t, synced.HasArchive)
	assert.True(t, storage.FileExists(model.GetArchivePath(synced)))

	// --- Failed generation cannot resurrect a false flag. ---
	failed.URL = "invalid://cannot-download"
	failed.CreateArchive = true
	failed.CreateEbook = true
	_, err = bookmarkDomain.UpdateBookmarkCache(ctx, failed, true, false)
	require.Error(t, err)
	got, err = bookmarkDomain.GetBookmark(ctx, model.DBID(failed.ID))
	require.NoError(t, err)
	assert.False(t, got.HasArchive)
	assert.False(t, got.HasEbook)
	assert.False(t, storage.FileExists(model.GetArchivePath(got)))
	assert.False(t, storage.FileExists(model.GetEbookPath(got)))

	// --- Deletion removes files; rows and flags disappear together. ---
	require.NoError(t, deps.Database().DeleteBookmarks(ctx, existing.ID))
	// Thumbnail may not exist in this test; only the archive/ebook do.
	_ = fs.Remove(model.GetThumbnailPath(&existing))
	require.NoError(t, fs.Remove(model.GetArchivePath(&existing)))
	require.NoError(t, fs.Remove(model.GetEbookPath(&existing)))
	_, err = bookmarkDomain.GetBookmark(ctx, model.DBID(existing.ID))
	require.ErrorIs(t, err, model.ErrBookmarkNotFound)
}
