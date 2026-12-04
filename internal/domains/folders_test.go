package domains_test

import (
	"context"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupFoldersTest creates two accounts with a three-level folder tree for
// the first user: root -> child -> grandchild.
func setupFoldersTest(t *testing.T) (model.DBID, model.DBID, model.Folder, model.Folder, model.Folder, model.Dependencies) {
	t.Helper()
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	alice, err := deps.Database().CreateAccount(ctx, model.Account{Username: "alice", Password: "pw", Owner: true})
	require.NoError(t, err)
	bob, err := deps.Database().CreateAccount(ctx, model.Account{Username: "bob", Password: "pw", Owner: false})
	require.NoError(t, err)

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

	return alice.ID, bob.ID, *root, *child, *grandchild, deps
}

func TestFoldersDomain_CreateAndList(t *testing.T) {
	ctx := context.Background()
	alice, bob, root, child, grandchild, deps := setupFoldersTest(t)
	domain := deps.Domains().Folders()

	t.Run("lists the whole tree and filtered children", func(t *testing.T) {
		all, err := domain.ListFolders(ctx, alice, nil)
		require.NoError(t, err)
		assert.Len(t, all, 3)

		rootID := root.ID
		children, err := domain.ListFolders(ctx, alice, &rootID)
		require.NoError(t, err)
		require.Len(t, children, 1)
		assert.Equal(t, child.ID, children[0].ID)

		zero := model.DBID(0)
		roots, err := domain.ListFolders(ctx, alice, &zero)
		require.NoError(t, err)
		require.Len(t, roots, 1)
		assert.Equal(t, root.ID, roots[0].ID)
	})

	t.Run("another user sees an empty tree", func(t *testing.T) {
		folders, err := domain.ListFolders(ctx, bob, nil)
		require.NoError(t, err)
		assert.Empty(t, folders)
	})

	t.Run("get is ownership scoped", func(t *testing.T) {
		folder, err := domain.GetFolder(ctx, alice, root.ID)
		require.NoError(t, err)
		assert.Equal(t, "root", folder.Name)

		_, err = domain.GetFolder(ctx, bob, root.ID)
		assert.ErrorIs(t, err, model.ErrFolderNotFound)

		_, err = domain.GetFolder(ctx, alice, model.DBID(9999))
		assert.ErrorIs(t, err, model.ErrFolderNotFound)
	})

	t.Run("three level depth is reachable", func(t *testing.T) {
		folder, err := domain.GetFolder(ctx, alice, grandchild.ID)
		require.NoError(t, err)
		assert.Equal(t, child.ID, folder.ParentID)
	})

	t.Run("empty name rejected", func(t *testing.T) {
		_, err := domain.CreateFolder(ctx, model.Folder{UserID: alice, Name: ""})
		assert.ErrorIs(t, err, model.ErrFolderInvalidName)
	})
}

func TestFoldersDomain_UpdateAndCycle(t *testing.T) {
	ctx := context.Background()
	alice, bob, root, child, grandchild, deps := setupFoldersTest(t)
	domain := deps.Domains().Folders()

	t.Run("rename works", func(t *testing.T) {
		updated, err := domain.UpdateFolder(ctx, alice, model.Folder{
			ID: root.ID, ParentID: 0, Name: "renamed root",
		})
		require.NoError(t, err)
		assert.Equal(t, "renamed root", updated.Name)
	})

	t.Run("moving under a descendant creates a cycle", func(t *testing.T) {
		// root -> child -> grandchild: moving root below grandchild closes
		// the tree into a loop and must be rejected.
		_, err := domain.UpdateFolder(ctx, alice, model.Folder{
			ID: root.ID, ParentID: grandchild.ID, Name: "renamed root",
		})
		assert.ErrorIs(t, err, model.ErrFolderCycle)

		// And again at the second level: child under grandchild.
		_, err = domain.UpdateFolder(ctx, alice, model.Folder{
			ID: child.ID, ParentID: grandchild.ID, Name: "child",
		})
		assert.ErrorIs(t, err, model.ErrFolderCycle)

		// The hierarchy is unchanged.
		fetched, err := domain.GetFolder(ctx, alice, root.ID)
		require.NoError(t, err)
		assert.Equal(t, model.DBID(0), fetched.ParentID)
	})

	t.Run("another user cannot touch the folder", func(t *testing.T) {
		_, err := domain.UpdateFolder(ctx, bob, model.Folder{
			ID: root.ID, ParentID: 0, Name: "hijack",
		})
		assert.ErrorIs(t, err, model.ErrFolderNotFound)
	})

	t.Run("updating a missing folder fails", func(t *testing.T) {
		_, err := domain.UpdateFolder(ctx, alice, model.Folder{ID: 9999, Name: "ghost"})
		assert.ErrorIs(t, err, model.ErrFolderNotFound)
	})
}

func TestFoldersDomain_DeleteStrategies(t *testing.T) {
	ctx := context.Background()
	alice, bob, _, _, _, deps := setupFoldersTest(t)
	domain := deps.Domains().Folders()
	db := deps.Database()

	// Add bookmarks in the child folder and at the root.
	saved, err := db.SaveBookmarks(ctx, true,
		model.BookmarkDTO{URL: "https://child-1.example.com", Title: "child 1"},
		model.BookmarkDTO{URL: "https://child-2.example.com", Title: "child 2"},
		model.BookmarkDTO{URL: "https://loose.example.com", Title: "loose"},
	)
	require.NoError(t, err)
	childBookmarkA := saved[0].ID
	childBookmarkB := saved[1].ID
	looseBookmark := saved[2].ID

	// Rebuild a dedicated child tree for deterministic deletion.
	target, err := domain.CreateFolder(ctx, model.Folder{UserID: alice, Name: "target"})
	require.NoError(t, err)
	nested, err := domain.CreateFolder(ctx, model.Folder{
		UserID: alice, ParentID: target.ID, Name: "nested",
	})
	require.NoError(t, err)

	require.NoError(t, db.UpdateBookmarkFolder(ctx, childBookmarkA, target.ID))
	require.NoError(t, db.UpdateBookmarkFolder(ctx, childBookmarkB, nested.ID))

	t.Run("invalid strategy rejected", func(t *testing.T) {
		err := domain.DeleteFolder(ctx, alice, target.ID, "bogus", 0)
		assert.ErrorIs(t, err, model.ErrInvalidDeleteStrategy)
	})

	t.Run("move without destination rejected", func(t *testing.T) {
		err := domain.DeleteFolder(ctx, alice, target.ID, model.FolderDeleteStrategyMove, 0)
		assert.ErrorIs(t, err, model.ErrFolderInvalidParent)
	})

	t.Run("another user cannot delete", func(t *testing.T) {
		err := domain.DeleteFolder(ctx, bob, target.ID, model.FolderDeleteStrategyKeep, 0)
		assert.ErrorIs(t, err, model.ErrFolderNotFound)
	})

	destination, err := domain.CreateFolder(ctx, model.Folder{UserID: alice, Name: "destination"})
	require.NoError(t, err)

	t.Run("move strategy keeps the bookmarks in destination", func(t *testing.T) {
		require.NoError(t, domain.DeleteFolder(ctx, alice, target.ID, model.FolderDeleteStrategyMove, destination.ID))

		for _, id := range []int{childBookmarkA, childBookmarkB} {
			bookmark, exists, err := db.GetBookmark(ctx, id, "")
			require.NoError(t, err)
			require.True(t, exists)
			assert.Equal(t, destination.ID, bookmark.FolderID)
		}

		// Folders and their descendants are gone.
		_, err := domain.GetFolder(ctx, alice, target.ID)
		assert.ErrorIs(t, err, model.ErrFolderNotFound)
		_, err = domain.GetFolder(ctx, alice, nested.ID)
		assert.ErrorIs(t, err, model.ErrFolderNotFound)
	})

	t.Run("keep strategy detaches a fresh subtree", func(t *testing.T) {
		keepTarget, err := domain.CreateFolder(ctx, model.Folder{UserID: alice, Name: "keep target"})
		require.NoError(t, err)
		require.NoError(t, db.UpdateBookmarkFolder(ctx, looseBookmark, keepTarget.ID))

		require.NoError(t, domain.DeleteFolder(ctx, alice, keepTarget.ID, model.FolderDeleteStrategyKeep, 0))

		bookmark, exists, err := db.GetBookmark(ctx, looseBookmark, "")
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, model.DBID(0), bookmark.FolderID)
	})

	t.Run("recursive strategy deletes contained bookmarks", func(t *testing.T) {
		recTarget, err := domain.CreateFolder(ctx, model.Folder{UserID: alice, Name: "rec target"})
		require.NoError(t, err)
		require.NoError(t, db.UpdateBookmarkFolder(ctx, childBookmarkA, recTarget.ID))

		require.NoError(t, domain.DeleteFolder(ctx, alice, recTarget.ID, model.FolderDeleteStrategyRecursive, 0))

		_, exists, err := db.GetBookmark(ctx, childBookmarkA, "")
		require.NoError(t, err)
		assert.False(t, exists)

		// The other bookmark still exists.
		_, exists, err = db.GetBookmark(ctx, childBookmarkB, "")
		require.NoError(t, err)
		assert.True(t, exists)
	})
}

func TestFoldersDomain_MoveBookmark(t *testing.T) {
	ctx := context.Background()
	alice, bob, root, _, _, deps := setupFoldersTest(t)
	domain := deps.Domains().Folders()
	db := deps.Database()

	saved, err := db.SaveBookmarks(ctx, true, model.BookmarkDTO{
		URL: "https://move-me.example.com", Title: "move me",
	})
	require.NoError(t, err)
	bookmarkID := saved[0].ID

	t.Run("moves into a folder and back to root", func(t *testing.T) {
		require.NoError(t, domain.MoveBookmark(ctx, alice, bookmarkID, root.ID))

		bookmark, exists, err := db.GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, root.ID, bookmark.FolderID)

		require.NoError(t, domain.MoveBookmark(ctx, alice, bookmarkID, 0))
		bookmark, _, err = db.GetBookmark(ctx, bookmarkID, "")
		require.NoError(t, err)
		assert.Equal(t, model.DBID(0), bookmark.FolderID)
	})

	t.Run("cross user folder is rejected", func(t *testing.T) {
		err := domain.MoveBookmark(ctx, bob, bookmarkID, root.ID)
		assert.ErrorIs(t, err, model.ErrFolderNotFound)
	})

	t.Run("missing bookmark and folder fail", func(t *testing.T) {
		assert.ErrorIs(t, domain.MoveBookmark(ctx, alice, 9999, root.ID), model.ErrBookmarkNotFound)
		assert.ErrorIs(t, domain.MoveBookmark(ctx, alice, bookmarkID, model.DBID(9999)), model.ErrFolderNotFound)
	})
}
