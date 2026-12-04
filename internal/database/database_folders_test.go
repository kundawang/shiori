package database

import (
	"context"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createTestAccounts creates two accounts and returns their IDs.
func createTestAccounts(t *testing.T, db model.DB) (model.DBID, model.DBID) {
	t.Helper()
	ctx := context.TODO()

	first, err := db.CreateAccount(ctx, model.Account{Username: "alice", Password: "secret", Owner: true})
	require.NoError(t, err)
	second, err := db.CreateAccount(ctx, model.Account{Username: "bob", Password: "secret", Owner: false})
	require.NoError(t, err)

	return first.ID, second.ID
}

func testFolderLifecycle(t *testing.T, db model.DB) {
	ctx := context.TODO()
	alice, bob := createTestAccounts(t, db)

	// Create a root folder and a three-level nested tree:
	// root -> child -> grandchild.
	root, err := db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "Projects"})
	require.NoError(t, err)
	require.NotZero(t, root.ID)
	assert.Equal(t, model.DBID(0), root.ParentID)

	child, err := db.CreateFolder(ctx, model.Folder{UserID: alice, ParentID: root.ID, Name: "Shiori"})
	require.NoError(t, err)

	grandchild, err := db.CreateFolder(ctx, model.Folder{UserID: alice, ParentID: child.ID, Name: "Docs"})
	require.NoError(t, err)

	t.Run("rename keeps the parent", func(t *testing.T) {
		updated, err := db.UpdateFolder(ctx, model.Folder{
			ID: root.ID, UserID: alice, ParentID: 0, Name: "Work",
		})
		require.NoError(t, err)
		assert.Equal(t, "Work", updated.Name)

		fetched, exists, err := db.GetFolder(ctx, root.ID)
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, "Work", fetched.Name)
	})

	t.Run("list is scoped to the user and supports parent filtering", func(t *testing.T) {
		// Bob has no folders.
		bobFolders, err := db.GetFolders(ctx, bob, nil)
		require.NoError(t, err)
		assert.Empty(t, bobFolders)

		// Alice sees the whole tree.
		aliceFolders, err := db.GetFolders(ctx, alice, nil)
		require.NoError(t, err)
		assert.Len(t, aliceFolders, 3)

		// Only the direct child of the root folder.
		rootID := root.ID
		children, err := db.GetFolders(ctx, alice, &rootID)
		require.NoError(t, err)
		require.Len(t, children, 1)
		assert.Equal(t, child.ID, children[0].ID)

		// Root listing.
		zero := model.DBID(0)
		roots, err := db.GetFolders(ctx, alice, &zero)
		require.NoError(t, err)
		require.Len(t, roots, 1)
		assert.Equal(t, root.ID, roots[0].ID)
	})

	t.Run("subtree walks every level", func(t *testing.T) {
		subtree, err := db.GetFolderSubtree(ctx, root.ID)
		require.NoError(t, err)
		assert.ElementsMatch(t, []model.DBID{root.ID, child.ID, grandchild.ID}, subtree)
	})

	t.Run("cycle is rejected when moving a folder under its descendant", func(t *testing.T) {
		// Moving root under grandchild would make root its own ancestor.
		_, err := db.UpdateFolder(ctx, model.Folder{
			ID: root.ID, UserID: alice, ParentID: grandchild.ID, Name: "Work",
		})
		assert.ErrorIs(t, err, model.ErrFolderCycle)

		// A folder cannot be its own parent.
		_, err = db.UpdateFolder(ctx, model.Folder{
			ID: child.ID, UserID: alice, ParentID: child.ID, Name: "Shiori",
		})
		assert.ErrorIs(t, err, model.ErrFolderCycle)

		// The tree must be unchanged.
		fetched, exists, err := db.GetFolder(ctx, root.ID)
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, model.DBID(0), fetched.ParentID)
	})

	t.Run("cross user parent is rejected", func(t *testing.T) {
		_, err := db.CreateFolder(ctx, model.Folder{
			UserID: bob, ParentID: root.ID, Name: "Intruder",
		})
		assert.ErrorIs(t, err, model.ErrFolderInvalidParent)

		_, err = db.UpdateFolder(ctx, model.Folder{
			ID: root.ID, UserID: alice, ParentID: 9999, Name: "Work",
		})
		assert.ErrorIs(t, err, model.ErrFolderInvalidParent)
	})

	t.Run("empty name is rejected", func(t *testing.T) {
		_, err := db.CreateFolder(ctx, model.Folder{UserID: alice, Name: ""})
		assert.ErrorIs(t, err, model.ErrFolderInvalidName)
	})

	t.Run("update and get on missing folder fail", func(t *testing.T) {
		_, exists, err := db.GetFolder(ctx, model.DBID(9999))
		require.NoError(t, err)
		assert.False(t, exists)

		_, err = db.UpdateFolder(ctx, model.Folder{ID: 9999, UserID: alice, Name: "ghost"})
		assert.ErrorIs(t, err, model.ErrFolderNotFound)
	})

	t.Run("folder exists helper", func(t *testing.T) {
		exists, err := db.FolderExists(ctx, root.ID)
		require.NoError(t, err)
		assert.True(t, exists)

		exists, err = db.FolderExists(ctx, model.DBID(9999))
		require.NoError(t, err)
		assert.False(t, exists)
	})
}

func testBookmarkFolderAssignment(t *testing.T, db model.DB) {
	ctx := context.TODO()
	alice, bob := createTestAccounts(t, db)

	folder, err := db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "Reading list"})
	require.NoError(t, err)
	bobFolder, err := db.CreateFolder(ctx, model.Folder{UserID: bob, Name: "Bob's list"})
	require.NoError(t, err)

	// Two bookmarks: existing bookmarks default to the root (folder_id = 0).
	first, err := db.SaveBookmarks(ctx, true, model.BookmarkDTO{URL: "https://a.example.com", Title: "A"})
	require.NoError(t, err)
	second, err := db.SaveBookmarks(ctx, true, model.BookmarkDTO{URL: "https://b.example.com", Title: "B"})
	require.NoError(t, err)

	bookmarkA := first[0].ID
	bookmarkB := second[0].ID

	fetched, exists, err := db.GetBookmark(ctx, bookmarkA, "")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, model.DBID(0), fetched.FolderID, "legacy bookmarks must default to root")

	// Move a bookmark into the folder.
	require.NoError(t, db.UpdateBookmarkFolder(ctx, bookmarkA, folder.ID))
	fetched, exists, err = db.GetBookmark(ctx, bookmarkA, "")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, folder.ID, fetched.FolderID)

	// A bookmark belongs to at most one folder: moving it replaces the
	// previous assignment.
	require.NoError(t, db.UpdateBookmarkFolder(ctx, bookmarkA, 0))
	fetched, _, err = db.GetBookmark(ctx, bookmarkA, "")
	require.NoError(t, err)
	assert.Equal(t, model.DBID(0), fetched.FolderID)

	t.Run("moving to a missing folder fails", func(t *testing.T) {
		assert.ErrorIs(t, db.UpdateBookmarkFolder(ctx, bookmarkB, model.DBID(9999)), model.ErrFolderNotFound)
	})

	t.Run("moving a missing bookmark fails", func(t *testing.T) {
		assert.ErrorIs(t, db.UpdateBookmarkFolder(ctx, 9999, folder.ID), model.ErrBookmarkNotFound)
	})

	t.Run("folder filtering and counting", func(t *testing.T) {
		require.NoError(t, db.UpdateBookmarkFolder(ctx, bookmarkA, folder.ID))
		require.NoError(t, db.UpdateBookmarkFolder(ctx, bookmarkB, folder.ID))

		folderID := folder.ID
		inFolder, err := db.GetBookmarks(ctx, model.DBGetBookmarksOptions{FolderID: &folderID})
		require.NoError(t, err)
		assert.Len(t, inFolder, 2)

		zero := model.DBID(0)
		atRoot, err := db.GetBookmarks(ctx, model.DBGetBookmarksOptions{FolderID: &zero})
		require.NoError(t, err)
		assert.Empty(t, atRoot)

		count, err := db.GetBookmarksCount(ctx, model.DBGetBookmarksOptions{FolderID: &folderID})
		require.NoError(t, err)
		assert.Equal(t, 2, count)

		// Move one back to root and re-check.
		require.NoError(t, db.UpdateBookmarkFolder(ctx, bookmarkB, 0))
		count, err = db.GetBookmarksCount(ctx, model.DBGetBookmarksOptions{FolderID: &zero})
		require.NoError(t, err)
		assert.Equal(t, 1, count)
	})

	t.Run("folder counters include bookmarks and children", func(t *testing.T) {
		child, err := db.CreateFolder(ctx, model.Folder{UserID: alice, ParentID: folder.ID, Name: "Nested"})
		require.NoError(t, err)

		dto, exists, err := db.GetFolder(ctx, folder.ID)
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, int64(1), dto.BookmarkCount)
		assert.Equal(t, int64(1), dto.ChildCount)

		_ = child
		_ = bobFolder
	})
}

func testFolderDeleteStrategies(t *testing.T, db model.DB) {
	ctx := context.TODO()
	alice, bob := createTestAccounts(t, db)

	// Tree for alice: parent -> child, with one bookmark in each folder and
	// one bookmark at the root.
	parent, err := db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "Parent"})
	require.NoError(t, err)
	child, err := db.CreateFolder(ctx, model.Folder{UserID: alice, ParentID: parent.ID, Name: "Child"})
	require.NoError(t, err)
	destination, err := db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "Destination"})
	require.NoError(t, err)
	bobFolder, err := db.CreateFolder(ctx, model.Folder{UserID: bob, Name: "Bob folder"})
	require.NoError(t, err)

	saved, err := db.SaveBookmarks(ctx, true,
		model.BookmarkDTO{URL: "https://in-parent.example.com", Title: "in parent"},
		model.BookmarkDTO{URL: "https://in-child.example.com", Title: "in child"},
		model.BookmarkDTO{URL: "https://root.example.com", Title: "root"},
	)
	require.NoError(t, err)
	require.Len(t, saved, 3)

	inParent := saved[0].ID
	inChild := saved[1].ID
	rootBookmark := saved[2].ID

	require.NoError(t, db.UpdateBookmarkFolder(ctx, inParent, parent.ID))
	require.NoError(t, db.UpdateBookmarkFolder(ctx, inChild, child.ID))

	t.Run("keep strategy detaches bookmarks to the root", func(t *testing.T) {
		require.NoError(t, db.DeleteFolder(ctx, parent.ID, model.FolderDeleteStrategyKeep, 0))

		for _, id := range []int{inParent, inChild} {
			bookmark, exists, err := db.GetBookmark(ctx, id, "")
			require.NoError(t, err)
			require.True(t, exists)
			assert.Equal(t, model.DBID(0), bookmark.FolderID, "bookmark %d must be kept at root", id)
		}

		exists, err := db.FolderExists(ctx, parent.ID)
		require.NoError(t, err)
		assert.False(t, exists)
		exists, err = db.FolderExists(ctx, child.ID)
		require.NoError(t, err)
		assert.False(t, exists, "descendant folders must be removed")
	})

	// Rebuild the tree for the move strategy test.
	parent, err = db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "Parent 2"})
	require.NoError(t, err)
	child, err = db.CreateFolder(ctx, model.Folder{UserID: alice, ParentID: parent.ID, Name: "Child 2"})
	require.NoError(t, err)
	require.NoError(t, db.UpdateBookmarkFolder(ctx, inParent, parent.ID))
	require.NoError(t, db.UpdateBookmarkFolder(ctx, inChild, child.ID))

	t.Run("move strategy relocates the bookmarks", func(t *testing.T) {
		require.NoError(t, db.DeleteFolder(ctx, parent.ID, model.FolderDeleteStrategyMove, destination.ID))

		for _, id := range []int{inParent, inChild} {
			bookmark, exists, err := db.GetBookmark(ctx, id, "")
			require.NoError(t, err)
			require.True(t, exists)
			assert.Equal(t, destination.ID, bookmark.FolderID)
		}
	})

	// Rebuild again for the recursive strategy.
	parent, err = db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "Parent 3"})
	require.NoError(t, err)
	child, err = db.CreateFolder(ctx, model.Folder{UserID: alice, ParentID: parent.ID, Name: "Child 3"})
	require.NoError(t, err)
	require.NoError(t, db.UpdateBookmarkFolder(ctx, inParent, parent.ID))
	require.NoError(t, db.UpdateBookmarkFolder(ctx, inChild, child.ID))

	t.Run("recursive strategy deletes the bookmarks", func(t *testing.T) {
		require.NoError(t, db.DeleteFolder(ctx, parent.ID, model.FolderDeleteStrategyRecursive, 0))

		_, exists, err := db.GetBookmark(ctx, inParent, "")
		require.NoError(t, err)
		assert.False(t, exists)
		_, exists, err = db.GetBookmark(ctx, inChild, "")
		require.NoError(t, err)
		assert.False(t, exists)

		// The untouched root bookmark survives.
		_, exists, err = db.GetBookmark(ctx, rootBookmark, "")
		require.NoError(t, err)
		assert.True(t, exists)
	})

	t.Run("invalid inputs are rejected", func(t *testing.T) {
		assert.ErrorIs(t,
			db.DeleteFolder(ctx, destination.ID, "nonsense", 0),
			model.ErrInvalidDeleteStrategy)
		assert.ErrorIs(t,
			db.DeleteFolder(ctx, model.DBID(9999), model.FolderDeleteStrategyKeep, 0),
			model.ErrFolderNotFound)
		// Cannot move into another user's folder.
		folder, err := db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "To delete"})
		require.NoError(t, err)
		assert.ErrorIs(t,
			db.DeleteFolder(ctx, folder.ID, model.FolderDeleteStrategyMove, bobFolder.ID),
			model.ErrFolderInvalidParent)
	})
}

func testFolderTagSearchAndExportUnaffected(t *testing.T, db model.DB) {
	ctx := context.TODO()
	alice, _ := createTestAccounts(t, db)

	folder, err := db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "Tagged"})
	require.NoError(t, err)

	saved, err := db.SaveBookmarks(ctx, true, model.BookmarkDTO{
		URL:   "https://tagged.example.com",
		Title: "Tagged bookmark",
		Tags:  []model.TagDTO{{Tag: model.Tag{Name: "go"}}},
	})
	require.NoError(t, err)
	bookmarkID := saved[0].ID
	require.NoError(t, db.UpdateBookmarkFolder(ctx, bookmarkID, folder.ID))

	// Tag search still finds bookmarks stored in a folder.
	results, err := db.GetBookmarks(ctx, model.DBGetBookmarksOptions{Tags: []string{"go"}})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, bookmarkID, results[0].ID)
	assert.Equal(t, folder.ID, results[0].FolderID)

	// Unfiltered listing (used by the export command) still returns every
	// bookmark regardless of its folder.
	all, err := db.GetBookmarks(ctx, model.DBGetBookmarksOptions{})
	require.NoError(t, err)
	assert.Len(t, all, 1)
}

func testFolderAccountDeletionCascade(t *testing.T, db model.DB) {
	ctx := context.TODO()
	alice, _ := createTestAccounts(t, db)

	folder, err := db.CreateFolder(ctx, model.Folder{UserID: alice, Name: "Owned folder"})
	require.NoError(t, err)

	saved, err := db.SaveBookmarks(ctx, true, model.BookmarkDTO{
		URL: "https://cascade.example.com", Title: "cascade",
	})
	require.NoError(t, err)
	bookmarkID := saved[0].ID
	require.NoError(t, db.UpdateBookmarkFolder(ctx, bookmarkID, folder.ID))

	// Deleting the account cascades to its folders; the bookmark must not
	// keep a dangling folder reference but fall back to the root.
	require.NoError(t, db.DeleteAccount(ctx, alice))

	folderExists, err := db.FolderExists(ctx, folder.ID)
	require.NoError(t, err)
	assert.False(t, folderExists, "the account's folders must be removed")

	bookmark, exists, err := db.GetBookmark(ctx, bookmarkID, "")
	require.NoError(t, err)
	require.True(t, exists, "the bookmark itself must survive")
	assert.Equal(t, model.DBID(0), bookmark.FolderID, "orphan folder reference must be reset to root")
}
