package model

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jmoiron/sqlx"
)

type DBID int

// Scan implements sql.Scanner so nullable foreign keys, where SQL NULL
// represents the root (e.g. a bookmark without a folder), are normalized
// to the zero DBID value.
func (id *DBID) Scan(src any) error {
	if src == nil {
		*id = 0
		return nil
	}

	switch value := src.(type) {
	case int64:
		*id = DBID(value)
	case int:
		*id = DBID(value)
	case []byte:
		parsed, err := strconv.Atoi(string(value))
		if err != nil {
			return err
		}
		*id = DBID(parsed)
	case string:
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		*id = DBID(parsed)
	default:
		return fmt.Errorf("unsupported type for DBID: %T", src)
	}

	return nil
}

// DB is interface for accessing and manipulating data in database.
type DB interface {
	// WriterDB is the underlying sqlx.DB
	WriterDB() *sqlx.DB

	// ReaderDB is the underlying sqlx.DB
	ReaderDB() *sqlx.DB

	// Flavor is the flavor of the database
	// Flavor() sqlbuilder.Flavor

	// Init initializes the database
	Init(ctx context.Context) error

	// Migrate runs migrations for this database
	Migrate(ctx context.Context) error

	// GetDatabaseSchemaVersion gets the version of the database
	GetDatabaseSchemaVersion(ctx context.Context) (string, error)

	// SetDatabaseSchemaVersion sets the version of the database
	SetDatabaseSchemaVersion(ctx context.Context, version string) error

	// SaveBookmarks saves bookmarks data to database.
	SaveBookmarks(ctx context.Context, create bool, bookmarks ...BookmarkDTO) ([]BookmarkDTO, error)

	// SaveBookmark saves a single bookmark to database without handling tags.
	// It only updates the bookmark data in the database.
	SaveBookmark(ctx context.Context, bookmark Bookmark) error

	// GetBookmarks fetch list of bookmarks based on submitted options.
	GetBookmarks(ctx context.Context, opts DBGetBookmarksOptions) ([]BookmarkDTO, error)

	// GetBookmarksCount get count of bookmarks in database.
	GetBookmarksCount(ctx context.Context, opts DBGetBookmarksOptions) (int, error)

	// DeleteBookmarks removes all record with matching ids from database.
	DeleteBookmarks(ctx context.Context, ids ...int) error

	// GetBookmark fetches bookmark based on its ID or URL.
	GetBookmark(ctx context.Context, id int, url string) (BookmarkDTO, bool, error)

	// CreateAccount saves new account in database
	CreateAccount(ctx context.Context, a Account) (*Account, error)

	// UpdateAccount updates account in database
	UpdateAccount(ctx context.Context, a Account) error

	// ListAccounts fetch list of account (without its password) with matching keyword.
	ListAccounts(ctx context.Context, opts DBListAccountsOptions) ([]Account, error)

	// GetAccount fetch account with matching username.
	GetAccount(ctx context.Context, id DBID) (*Account, bool, error)

	// DeleteAccount removes account with matching id
	DeleteAccount(ctx context.Context, id DBID) error

	// CreateTags creates new tags in database.
	CreateTags(ctx context.Context, tags ...Tag) ([]Tag, error)

	// CreateTag creates a new tag in database.
	CreateTag(ctx context.Context, tag Tag) (Tag, error)

	// GetTags fetch list of tags and its frequency from database.
	GetTags(ctx context.Context, opts DBListTagsOptions) ([]TagDTO, error)

	// RenameTag change the name of a tag.
	RenameTag(ctx context.Context, id int, newName string) error

	// GetTag fetch a tag by its ID.
	GetTag(ctx context.Context, id int) (TagDTO, bool, error)

	// UpdateTag updates a tag in the database.
	UpdateTag(ctx context.Context, tag Tag) error

	// DeleteTag removes a tag from the database.
	DeleteTag(ctx context.Context, id int) error

	// BulkUpdateBookmarkTags updates tags for multiple bookmarks.
	// It ensures that all bookmarks and tags exist before proceeding.
	BulkUpdateBookmarkTags(ctx context.Context, bookmarkIDs []int, tagIDs []int) error

	// AddTagToBookmark adds a tag to a bookmark
	AddTagToBookmark(ctx context.Context, bookmarkID int, tagID int) error

	// RemoveTagFromBookmark removes a tag from a bookmark
	RemoveTagFromBookmark(ctx context.Context, bookmarkID int, tagID int) error

	// TagExists checks if a tag with the given ID exists in the database
	TagExists(ctx context.Context, tagID int) (bool, error)

	// BookmarkExists checks if a bookmark with the given ID exists in the database
	BookmarkExists(ctx context.Context, bookmarkID int) (bool, error)

	// CreateFolder creates a new folder owned by the given user.
	// A parentID of 0 places the folder at the user's root.
	CreateFolder(ctx context.Context, folder Folder) (*Folder, error)

	// UpdateFolder updates the name and/or parent of a folder.
	// It must reject parent changes that would create a cycle and
	// parent folders owned by another user.
	UpdateFolder(ctx context.Context, folder Folder) (*Folder, error)

	// GetFolder fetches a folder by its ID.
	// It returns the folder and a boolean indicating whether it exists.
	GetFolder(ctx context.Context, id DBID) (*FolderDTO, bool, error)

	// GetFolders lists the folders owned by the given user.
	// When parentID is non-nil only the direct children of that folder are
	// returned; a parentID of 0 returns the root folders. When nil the whole
	// tree of the user is returned.
	GetFolders(ctx context.Context, userID DBID, parentID *DBID) ([]FolderDTO, error)

	// GetFolderSubtree returns the IDs of the given folder and of all its
	// descendants, regardless of depth.
	GetFolderSubtree(ctx context.Context, folderID DBID) ([]DBID, error)

	// DeleteFolder removes a folder. The strategy defines what happens to
	// the bookmarks it (or its descendants) contains:
	//   - FolderDeleteStrategyKeep: bookmarks are moved to the user's root.
	//   - FolderDeleteStrategyMove: bookmarks are moved to destinationID.
	//   - FolderDeleteStrategyRecursive: contained bookmarks are deleted.
	// All descendant folders are removed in every case.
	DeleteFolder(ctx context.Context, folderID DBID, strategy string, destinationID DBID) error

	// FolderExists checks if a folder with the given ID exists in the database.
	FolderExists(ctx context.Context, folderID DBID) (bool, error)

	// UpdateBookmarkFolder moves a bookmark to the given folder.
	// A folderID of 0 moves the bookmark to the user's root. It must reject
	// folders owned by another user.
	UpdateBookmarkFolder(ctx context.Context, bookmarkID int, folderID DBID) error
}

// DBOrderMethod is the order method for getting bookmarks
type DBOrderMethod int

const (
	// DefaultOrder is oldest to newest.
	DefaultOrder DBOrderMethod = iota
	// ByLastAdded is from newest addition to the oldest.
	ByLastAdded
	// ByLastModified is from latest modified to the oldest.
	ByLastModified
)

// DBGetBookmarksOptions is options for fetching bookmarks from database.
type DBGetBookmarksOptions struct {
	IDs          []int
	Tags         []string
	ExcludedTags []string
	Keyword      string
	WithContent  bool
	OrderMethod  DBOrderMethod
	Limit        int
	Offset       int
	// FolderID filters bookmarks by their containing folder. When non-nil,
	// a value of 0 returns root bookmarks (no folder) while any other value
	// returns the bookmarks of that specific folder.
	FolderID *DBID
}

// DBListAccountsOptions is options for fetching accounts from database.
type DBListAccountsOptions struct {
	// Filter accounts by a keyword
	Keyword string
	// Filter accounts by exact useranme
	Username string
	// Return owner accounts only
	Owner bool
	// Retrieve password content
	WithPassword bool
}

type DBTagOrderBy string

const (
	DBTagOrderByTagName DBTagOrderBy = "name"
)

// DBListTagsOptions is options for fetching tags from database.
type DBListTagsOptions struct {
	BookmarkID        int
	WithBookmarkCount bool
	OrderBy           DBTagOrderBy
	Search            string
}
