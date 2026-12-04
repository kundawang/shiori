package api_v1

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// folderHTTPFixture holds a ready to use pair of users and a three-level
// folder tree owned by alice.
type folderHTTPFixture struct {
	alice      *model.AccountDTO
	bob        *model.AccountDTO
	root       model.Folder
	child      model.Folder
	grandchild model.Folder
	bookmarkID int
}

func setupFolderHTTPFixture(t *testing.T, deps model.Dependencies) folderHTTPFixture {
	t.Helper()
	ctx := context.Background()

	aliceAccount, err := deps.Database().CreateAccount(ctx, model.Account{
		Username: "alice-http", Password: "pw", Owner: true,
	})
	require.NoError(t, err)
	bobAccount, err := deps.Database().CreateAccount(ctx, model.Account{
		Username: "bob-http", Password: "pw", Owner: false,
	})
	require.NoError(t, err)

	alice := aliceAccount.ToDTO()
	bob := bobAccount.ToDTO()

	root, err := deps.Domains().Folders().CreateFolder(ctx, model.Folder{
		UserID: alice.ID, Name: "root",
	})
	require.NoError(t, err)
	child, err := deps.Domains().Folders().CreateFolder(ctx, model.Folder{
		UserID: alice.ID, ParentID: root.ID, Name: "child",
	})
	require.NoError(t, err)
	grandchild, err := deps.Domains().Folders().CreateFolder(ctx, model.Folder{
		UserID: alice.ID, ParentID: child.ID, Name: "grandchild",
	})
	require.NoError(t, err)

	saved, err := deps.Database().SaveBookmarks(ctx, true, model.BookmarkDTO{
		URL: "https://http-folder.example.com", Title: "http folder",
	})
	require.NoError(t, err)

	return folderHTTPFixture{
		alice:      &alice,
		bob:        &bob,
		root:       *root,
		child:      *child,
		grandchild: *grandchild,
		bookmarkID: saved[0].ID,
	}
}

func TestHandleListFolders(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	fixture := setupFolderHTTPFixture(t, deps)

	t.Run("requires authentication", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleListFolders, "GET", "/api/v1/folders")
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("returns only the caller's folders", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleListFolders, "GET", "/api/v1/folders",
			testutil.WithAccount(fixture.alice))
		require.Equal(t, http.StatusOK, w.Code)

		resp := testutil.NewTestResponseFromRecorder(w)
		resp.AssertOk(t)
		resp.AssertMessageIsListLength(t, 3)

		w = testutil.PerformRequest(deps, HandleListFolders, "GET", "/api/v1/folders",
			testutil.WithAccount(fixture.bob))
		require.Equal(t, http.StatusOK, w.Code)
		resp = testutil.NewTestResponseFromRecorder(w)
		resp.AssertMessageIsEmptyList(t)
	})

	t.Run("filters by parent", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleListFolders, "GET", "/api/v1/folders",
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestQueryParam("parentId", strconv.Itoa(int(fixture.root.ID))))
		require.Equal(t, http.StatusOK, w.Code)
		resp := testutil.NewTestResponseFromRecorder(w)
		resp.AssertMessageIsListLength(t, 1)
	})

	t.Run("rejects an invalid parent id", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleListFolders, "GET", "/api/v1/folders",
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestQueryParam("parentId", "nope"))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})
}

func TestHandleFolderCRUD(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	fixture := setupFolderHTTPFixture(t, deps)

	t.Run("create requires auth and a name", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleCreateFolder, "POST", "/api/v1/folders",
			testutil.WithBody(`{"name": "no auth"}`))
		require.Equal(t, http.StatusUnauthorized, w.Code)

		w = testutil.PerformRequest(deps, HandleCreateFolder, "POST", "/api/v1/folders",
			testutil.WithAccount(fixture.alice), testutil.WithBody(`{"name": ""}`))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("create a nested folder", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleCreateFolder, "POST", "/api/v1/folders",
			testutil.WithAccount(fixture.alice),
			testutil.WithBody(`{"name": "new child", "parentId": `+strconv.Itoa(int(fixture.root.ID))+`}`))
		require.Equal(t, http.StatusCreated, w.Code)

		resp := testutil.NewTestResponseFromRecorder(w)
		resp.AssertMessageJSONKeyValue(t, "name", func(t *testing.T, value any) {
			require.Equal(t, "new child", value)
		})
		resp.AssertMessageJSONKeyValue(t, "parentId", func(t *testing.T, value any) {
			require.Equal(t, float64(fixture.root.ID), value)
		})
	})

	t.Run("get is ownership scoped", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleGetFolder, "GET", "/api/v1/folders/"+strconv.Itoa(int(fixture.root.ID)),
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.root.ID))))
		require.Equal(t, http.StatusOK, w.Code)

		w = testutil.PerformRequest(deps, HandleGetFolder, "GET", "/api/v1/folders/"+strconv.Itoa(int(fixture.root.ID)),
			testutil.WithAccount(fixture.bob),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.root.ID))))
		require.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("rename a folder", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleUpdateFolder, "PUT", "/api/v1/folders/"+strconv.Itoa(int(fixture.child.ID)),
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.child.ID))),
			testutil.WithBody(`{"name": "renamed child", "parentId": `+strconv.Itoa(int(fixture.root.ID))+`}`))
		require.Equal(t, http.StatusOK, w.Code)
		resp := testutil.NewTestResponseFromRecorder(w)
		resp.AssertMessageJSONKeyValue(t, "name", func(t *testing.T, value any) {
			require.Equal(t, "renamed child", value)
		})
	})

	t.Run("cyclic move is rejected", func(t *testing.T) {
		// Moving root below grandchild would create a loop.
		w := testutil.PerformRequest(deps, HandleUpdateFolder, "PUT", "/api/v1/folders/"+strconv.Itoa(int(fixture.root.ID)),
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.root.ID))),
			testutil.WithBody(`{"name": "root", "parentId": `+strconv.Itoa(int(fixture.grandchild.ID))+`}`))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("another user cannot update", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleUpdateFolder, "PUT", "/api/v1/folders/"+strconv.Itoa(int(fixture.root.ID)),
			testutil.WithAccount(fixture.bob),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.root.ID))),
			testutil.WithBody(`{"name": "hijack", "parentId": 0}`))
		require.Equal(t, http.StatusNotFound, w.Code)
	})
}

func TestHandleDeleteFolder(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()

	t.Run("strategy is mandatory and validated", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		fixture := setupFolderHTTPFixture(t, deps)

		w := testutil.PerformRequest(deps, HandleDeleteFolder, "DELETE", "/api/v1/folders/"+strconv.Itoa(int(fixture.root.ID)),
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.root.ID))),
			testutil.WithBody(`{"strategy": "nope"}`))
		require.Equal(t, http.StatusBadRequest, w.Code)

		w = testutil.PerformRequest(deps, HandleDeleteFolder, "DELETE", "/api/v1/folders/"+strconv.Itoa(int(fixture.root.ID)),
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.root.ID))),
			testutil.WithBody(`{}`))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("move requires a destination", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		fixture := setupFolderHTTPFixture(t, deps)

		w := testutil.PerformRequest(deps, HandleDeleteFolder, "DELETE", "/api/v1/folders/"+strconv.Itoa(int(fixture.child.ID)),
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.child.ID))),
			testutil.WithBody(`{"strategy": "move", "destinationId": 0}`))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("keep strategy preserves the bookmark at the root", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		fixture := setupFolderHTTPFixture(t, deps)
		require.NoError(t, deps.Domains().Folders().MoveBookmark(ctx, fixture.alice.ID, fixture.bookmarkID, fixture.child.ID))

		w := testutil.PerformRequest(deps, HandleDeleteFolder, "DELETE", "/api/v1/folders/"+strconv.Itoa(int(fixture.child.ID)),
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.child.ID))),
			testutil.WithBody(`{"strategy": "keep"}`))
		require.Equal(t, http.StatusNoContent, w.Code)

		bookmark, exists, err := deps.Database().GetBookmark(ctx, fixture.bookmarkID, "")
		require.NoError(t, err)
		require.True(t, exists)
		require.Equal(t, model.DBID(0), bookmark.FolderID)

		// The descendant grandchild was removed as well.
		_, exists, err = deps.Database().GetFolder(ctx, fixture.grandchild.ID)
		require.NoError(t, err)
		require.False(t, exists)
	})

	t.Run("recursive strategy deletes the bookmark", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		fixture := setupFolderHTTPFixture(t, deps)
		require.NoError(t, deps.Domains().Folders().MoveBookmark(ctx, fixture.alice.ID, fixture.bookmarkID, fixture.grandchild.ID))

		w := testutil.PerformRequest(deps, HandleDeleteFolder, "DELETE", "/api/v1/folders/"+strconv.Itoa(int(fixture.root.ID)),
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.root.ID))),
			testutil.WithBody(`{"strategy": "recursive"}`))
		require.Equal(t, http.StatusNoContent, w.Code)

		_, exists, err := deps.Database().GetBookmark(ctx, fixture.bookmarkID, "")
		require.NoError(t, err)
		require.False(t, exists)
	})

	t.Run("another user cannot delete", func(t *testing.T) {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		fixture := setupFolderHTTPFixture(t, deps)

		w := testutil.PerformRequest(deps, HandleDeleteFolder, "DELETE", "/api/v1/folders/"+strconv.Itoa(int(fixture.root.ID)),
			testutil.WithAccount(fixture.bob),
			testutil.WithRequestPathValue("id", strconv.Itoa(int(fixture.root.ID))),
			testutil.WithBody(`{"strategy": "keep"}`))
		require.Equal(t, http.StatusNotFound, w.Code)
	})
}

func TestHandleMoveBookmarkFolder(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	fixture := setupFolderHTTPFixture(t, deps)

	path := "/api/v1/bookmarks/" + strconv.Itoa(fixture.bookmarkID) + "/folder"

	t.Run("requires authentication", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleMoveBookmarkFolder, "PUT", path,
			testutil.WithRequestPathValue("id", strconv.Itoa(fixture.bookmarkID)),
			testutil.WithBody(`{"folderId": 1}`))
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("moves into a folder", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleMoveBookmarkFolder, "PUT", path,
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(fixture.bookmarkID)),
			testutil.WithBody(`{"folderId": `+strconv.Itoa(int(fixture.child.ID))+`}`))
		require.Equal(t, http.StatusOK, w.Code)

		bookmark, exists, err := deps.Database().GetBookmark(ctx, fixture.bookmarkID, "")
		require.NoError(t, err)
		require.True(t, exists)
		require.Equal(t, fixture.child.ID, bookmark.FolderID)
	})

	t.Run("moves back to root with zero", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleMoveBookmarkFolder, "PUT", path,
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", strconv.Itoa(fixture.bookmarkID)),
			testutil.WithBody(`{"folderId": 0}`))
		require.Equal(t, http.StatusOK, w.Code)

		bookmark, _, err := deps.Database().GetBookmark(ctx, fixture.bookmarkID, "")
		require.NoError(t, err)
		require.Equal(t, model.DBID(0), bookmark.FolderID)
	})

	t.Run("cross user move is rejected", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleMoveBookmarkFolder, "PUT", path,
			testutil.WithAccount(fixture.bob),
			testutil.WithRequestPathValue("id", strconv.Itoa(fixture.bookmarkID)),
			testutil.WithBody(`{"folderId": `+strconv.Itoa(int(fixture.root.ID))+`}`))
		require.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("invalid bookmark id is rejected", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleMoveBookmarkFolder, "PUT", "/api/v1/bookmarks/nope/folder",
			testutil.WithAccount(fixture.alice),
			testutil.WithRequestPathValue("id", "nope"),
			testutil.WithBody(`{"folderId": 0}`))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})
}
