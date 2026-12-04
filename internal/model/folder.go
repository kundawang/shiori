package model

import "errors"

// Folder is the database representation of a user-owned nested folder.
// A ParentID of 0 means the folder lives at the root of the user's tree.
type Folder struct {
	ID       DBID   `db:"id"        json:"id"`
	UserID   DBID   `db:"user_id"   json:"userId"`
	ParentID DBID   `db:"parent_id" json:"parentId"`
	Name     string `db:"name"      json:"name"`
}

// FolderDTO is the data transfer object for folders.
// It additionally carries the number of bookmarks directly stored in the
// folder and the number of direct child folders, which are populated by
// list queries.
type FolderDTO struct {
	Folder
	BookmarkCount int64 `db:"bookmark_count" json:"bookmarkCount"`
	ChildCount    int64 `db:"child_count"    json:"childCount"`
}

// Folder deletion strategies.
const (
	// FolderDeleteStrategyKeep moves the bookmarks of the deleted folder
	// (and of its descendants) to the root of the user's tree.
	FolderDeleteStrategyKeep = "keep"
	// FolderDeleteStrategyMove moves the bookmarks of the deleted folder
	// (and of its descendants) to DestinationID.
	FolderDeleteStrategyMove = "move"
	// FolderDeleteStrategyRecursive deletes the folder together with every
	// bookmark stored in it or in any of its descendants.
	FolderDeleteStrategyRecursive = "recursive"
)

// Errors returned by the folders domain/database layers.
var (
	ErrFolderNotFound        = errors.New("folder not found")
	ErrFolderCycle           = errors.New("moving folder would create a cycle")
	ErrFolderInvalidName     = errors.New("folder name must not be empty")
	ErrFolderInvalidParent   = errors.New("invalid parent folder")
	ErrInvalidDeleteStrategy = errors.New("invalid folder deletion strategy")
)

// IsValidFolderDeleteStrategy reports whether strategy is one of the
// supported folder deletion strategies.
func IsValidFolderDeleteStrategy(strategy string) bool {
	switch strategy {
	case FolderDeleteStrategyKeep, FolderDeleteStrategyMove, FolderDeleteStrategyRecursive:
		return true
	}
	return false
}
