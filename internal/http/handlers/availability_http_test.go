package handlers

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/go-shiori/shiori/internal/domains"
	"github.com/go-shiori/shiori/internal/http/templates"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupAvailabilityHTTPTest creates a bookmark with a real archive and ebook
// file in storage and returns its ID plus the dependencies.
func setupAvailabilityHTTPTest(t *testing.T) (model.Dependencies, int) {
	t.Helper()

	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	require.NoError(t, templates.SetupTemplates(deps.Config()))

	bookmark := testutil.GetValidBookmark()
	bookmark.CreateArchive = true
	bookmark.CreateEbook = true
	saved, err := deps.Database().SaveBookmarks(context.Background(), true, *bookmark)
	require.NoError(t, err)
	require.Len(t, saved, 1)

	storage := deps.Domains().Storage()
	require.NoError(t, storage.WriteData(model.GetArchivePath(&saved[0]), []byte("warc-data")))
	require.NoError(t, storage.WriteData(model.GetEbookPath(&saved[0]), []byte("epub-data")))

	// Persist the availability the same way the generation flow would.
	synced, err := deps.Domains().Bookmarks().SyncBookmarkAvailability(
		context.Background(), model.DBID(saved[0].ID))
	require.NoError(t, err)
	require.True(t, synced.HasArchive)
	require.True(t, synced.HasEbook)

	return deps, saved[0].ID
}

// TestEbookDownloadMatchesFlag verifies hasEbook and the actual download
// always agree: an existing file downloads, a lost file returns 404 and
// self-heals the persisted flag.
func TestEbookDownloadMatchesFlag(t *testing.T) {
	deps, id := setupAvailabilityHTTPTest(t)
	ctx := context.Background()

	t.Run("existing ebook is downloadable and flag stays true", func(t *testing.T) {
		c, w := testutil.NewTestWebContextWithMethod("GET", "/bookmark/"+strconv.Itoa(id)+"/ebook")
		testutil.SetFakeUser(c)
		testutil.SetRequestPathValue(c, "id", strconv.Itoa(id))
		HandleBookmarkEbook(deps, c)
		require.Equal(t, http.StatusOK, w.Code)

		got, err := deps.Domains().Bookmarks().GetBookmark(ctx, model.DBID(id))
		require.NoError(t, err)
		assert.True(t, got.HasEbook)
	})

	t.Run("lost ebook returns 404 and repairs the stale flag", func(t *testing.T) {
		// Delete the file directly from storage, bypassing shiori.
		require.NoError(t, deps.Domains().Storage().FS().Remove(model.GetEbookPath(&model.BookmarkDTO{ID: id})))

		c, w := testutil.NewTestWebContextWithMethod("GET", "/bookmark/"+strconv.Itoa(id)+"/ebook")
		testutil.SetFakeUser(c)
		testutil.SetRequestPathValue(c, "id", strconv.Itoa(id))
		HandleBookmarkEbook(deps, c)
		require.Equal(t, http.StatusNotFound, w.Code)

		// The API flag must now agree with the failed download.
		got, err := deps.Domains().Bookmarks().GetBookmark(ctx, model.DBID(id))
		require.NoError(t, err)
		assert.False(t, got.HasEbook, "stale hasEbook flag repaired after 404")
	})
}

// TestArchiveDownloadMatchesFlag verifies the same guarantee for the archive.
func TestArchiveDownloadMatchesFlag(t *testing.T) {
	deps, id := setupAvailabilityHTTPTest(t)
	ctx := context.Background()

	t.Run("lost archive returns 404 and repairs the stale flag", func(t *testing.T) {
		require.NoError(t, deps.Domains().Storage().FS().Remove(model.GetArchivePath(&model.BookmarkDTO{ID: id})))

		c, w := testutil.NewTestWebContextWithMethod("GET", "/bookmark/"+strconv.Itoa(id)+"/archive")
		testutil.SetFakeUser(c)
		testutil.SetRequestPathValue(c, "id", strconv.Itoa(id))
		HandleBookmarkArchive(deps, c)
		require.Equal(t, http.StatusNotFound, w.Code)

		got, err := deps.Domains().Bookmarks().GetBookmark(ctx, model.DBID(id))
		require.NoError(t, err)
		assert.False(t, got.HasArchive, "stale hasArchive flag repaired after 404")
		assert.True(t, got.HasEbook, "unrelated ebook flag untouched")
	})
}

// TestAvailabilityCannotProbePrivateBookmarks verifies the availability flags
// cannot be used as a side channel to probe another user's private files:
// unauthenticated requests to a private bookmark's archive/ebook are rejected
// at the bookmark access check, before any storage state is exposed.
func TestAvailabilityCannotProbePrivateBookmarks(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)
	require.NoError(t, templates.SetupTemplates(deps.Config()))

	// Private bookmark (Public defaults to 0) with archive and ebook files.
	bookmark := testutil.GetValidBookmark()
	saved, err := deps.Database().SaveBookmarks(context.Background(), true, *bookmark)
	require.NoError(t, err)
	id := saved[0].ID
	storage := deps.Domains().Storage()
	require.NoError(t, storage.WriteData(model.GetArchivePath(&saved[0]), []byte("warc")))
	require.NoError(t, storage.WriteData(model.GetEbookPath(&saved[0]), []byte("epub")))
	_, err = deps.Domains().Bookmarks().SyncBookmarkAvailability(context.Background(), model.DBID(id))
	require.NoError(t, err)

	// A second, unrelated user (not logged in) must get the login redirect,
	// never a 200 or a storage-derived 404 that would confirm the file exists.
	cases := map[string]func(model.Dependencies, model.WebContext){
		"archive": HandleBookmarkArchive,
		"ebook":   HandleBookmarkEbook,
	}
	for name, handler := range cases {
		c, w := testutil.NewTestWebContextWithMethod("GET", "/bookmark/"+strconv.Itoa(id)+"/"+name)
		testutil.SetRequestPathValue(c, "id", strconv.Itoa(id))
		handler(deps, c)
		// Both endpoints share getBookmark's access control: private +
		// anonymous yields a redirect, leaking no file availability.
		require.Equal(t, http.StatusFound, w.Code, "anonymous access denied for %s", name)
	}
}

// TestListFlagsArePersistedNotProbed verifies the listing serves database
// flags even when storage is unavailable/empty (no per-file stat in the list
// path), which is both the performance fix and what keeps listing identical
// regardless of who calls it.
func TestListFlagsArePersistedNotProbed(t *testing.T) {
	deps, id := setupAvailabilityHTTPTest(t)
	ctx := context.Background()

	stored, ok, err := deps.Database().GetBookmark(ctx, id, "")
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, stored.HasArchive)
	require.True(t, stored.HasEbook)

	// Swap in empty storage: listing must still report the persisted flags.
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, afero.NewMemMapFs()))

	listed, err := deps.Domains().Bookmarks().GetBookmarks(ctx, []int{id})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.True(t, listed[0].HasArchive)
	assert.True(t, listed[0].HasEbook)
}
