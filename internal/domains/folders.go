package domains

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-shiori/shiori/internal/database"
	"github.com/go-shiori/shiori/internal/model"
)

type foldersDomain struct {
	deps model.Dependencies
}

func NewFoldersDomain(deps model.Dependencies) model.FoldersDomain {
	return &foldersDomain{deps: deps}
}

// ListFolders returns the folders owned by the requesting user.
func (d *foldersDomain) ListFolders(ctx context.Context, userID model.DBID, parentID *model.DBID) ([]model.FolderDTO, error) {
	folders, err := d.deps.Database().GetFolders(ctx, userID, parentID)
	if err != nil {
		return nil, fmt.Errorf("failed to list folders: %w", err)
	}
	return folders, nil
}

// GetFolder returns a folder, enforcing that it belongs to the requesting
// user.
func (d *foldersDomain) GetFolder(ctx context.Context, userID, folderID model.DBID) (*model.FolderDTO, error) {
	folder, exists, err := d.deps.Database().GetFolder(ctx, folderID)
	if err != nil {
		return nil, fmt.Errorf("failed to get folder: %w", err)
	}
	if !exists {
		return nil, model.ErrFolderNotFound
	}
	if folder.UserID != userID {
		// Do not disclose the existence of another user's folder.
		return nil, model.ErrFolderNotFound
	}
	return folder, nil
}

// CreateFolder creates a folder owned by the requesting user.
func (d *foldersDomain) CreateFolder(ctx context.Context, folder model.Folder) (*model.Folder, error) {
	if folder.Name == "" {
		return nil, model.ErrFolderInvalidName
	}

	created, err := d.deps.Database().CreateFolder(ctx, folder)
	if err != nil {
		return nil, d.normalizeError(err)
	}
	return created, nil
}

// UpdateFolder renames and/or moves a folder owned by the requesting user.
func (d *foldersDomain) UpdateFolder(ctx context.Context, userID model.DBID, folder model.Folder) (*model.Folder, error) {
	if folder.Name == "" {
		return nil, model.ErrFolderInvalidName
	}

	existing, exists, err := d.deps.Database().GetFolder(ctx, folder.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get folder: %w", err)
	}
	if !exists {
		return nil, model.ErrFolderNotFound
	}
	if existing.UserID != userID {
		return nil, model.ErrFolderNotFound
	}

	updated, err := d.deps.Database().UpdateFolder(ctx, folder)
	if err != nil {
		return nil, d.normalizeError(err)
	}
	return updated, nil
}

// DeleteFolder removes a folder owned by the requesting user. The strategy
// decides what happens to the bookmarks stored in the removed subtree.
func (d *foldersDomain) DeleteFolder(ctx context.Context, userID, folderID model.DBID, strategy string, destinationID model.DBID) error {
	if !model.IsValidFolderDeleteStrategy(strategy) {
		return model.ErrInvalidDeleteStrategy
	}

	existing, exists, err := d.deps.Database().GetFolder(ctx, folderID)
	if err != nil {
		return fmt.Errorf("failed to get folder: %w", err)
	}
	if !exists {
		return model.ErrFolderNotFound
	}
	if existing.UserID != userID {
		return model.ErrFolderNotFound
	}

	if strategy == model.FolderDeleteStrategyMove && destinationID == 0 {
		return model.ErrFolderInvalidParent
	}

	if err := d.deps.Database().DeleteFolder(ctx, folderID, strategy, destinationID); err != nil {
		return d.normalizeError(err)
	}
	return nil
}

// MoveBookmark assigns a bookmark to a folder. Both the bookmark and the
// destination folder must belong to the requesting user; a folderID of 0
// detaches the bookmark to the root.
func (d *foldersDomain) MoveBookmark(ctx context.Context, userID model.DBID, bookmarkID int, folderID model.DBID) error {
	bookmark, exists, err := d.deps.Database().GetBookmark(ctx, bookmarkID, "")
	if err != nil {
		return fmt.Errorf("failed to get bookmark: %w", err)
	}
	if !exists {
		return model.ErrBookmarkNotFound
	}

	if folderID != 0 {
		folder, folderExists, err := d.deps.Database().GetFolder(ctx, folderID)
		if err != nil {
			return fmt.Errorf("failed to get folder: %w", err)
		}
		if !folderExists {
			return model.ErrFolderNotFound
		}
		if folder.UserID != userID {
			return model.ErrFolderNotFound
		}
	}

	// Reject moving a bookmark that is already stored inside another user's
	// folder. The data model does not yet bind bookmarks to an owner, so any
	// mismatch with the caller is treated as unauthorized access.
	if bookmark.FolderID != 0 {
		currentFolder, currentExists, err := d.deps.Database().GetFolder(ctx, bookmark.FolderID)
		if err != nil {
			return fmt.Errorf("failed to get current folder: %w", err)
		}
		if currentExists && currentFolder.UserID != userID {
			return model.ErrUnauthorized
		}
	}

	if err := d.deps.Database().UpdateBookmarkFolder(ctx, bookmarkID, folderID); err != nil {
		return d.normalizeError(err)
	}
	return nil
}

// normalizeError maps database driver errors onto the model errors used by
// the rest of the application.
func (d *foldersDomain) normalizeError(err error) error {
	if errors.Is(err, database.ErrNotFound) {
		return model.ErrFolderNotFound
	}
	return err
}
