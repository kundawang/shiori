package model

import (
	"context"
	"io/fs"
	"os"
	"time"

	"github.com/go-shiori/warc"
	"github.com/spf13/afero"
)

type BookmarksDomain interface {
	HasEbook(b *BookmarkDTO) bool
	HasArchive(b *BookmarkDTO) bool
	HasThumbnail(b *BookmarkDTO) bool
	GetBookmark(ctx context.Context, id DBID) (*BookmarkDTO, error)
	GetBookmarks(ctx context.Context, ids []int) ([]BookmarkDTO, error)
	UpdateBookmarkCache(ctx context.Context, bookmark BookmarkDTO, keepMetadata bool, skipExist bool) (*BookmarkDTO, error)
	BulkUpdateBookmarkTags(ctx context.Context, bookmarkIDs []int, tagIDs []int) error
	AddTagToBookmark(ctx context.Context, bookmarkID int, tagID int) error
	RemoveTagFromBookmark(ctx context.Context, bookmarkID int, tagID int) error
	BookmarkExists(ctx context.Context, id int) (bool, error)
}

type AuthDomain interface {
	CheckToken(ctx context.Context, userJWT string) (*AccountDTO, error)
	GetAccountFromCredentials(ctx context.Context, username, password string) (*AccountDTO, error)
	CreateTokenForAccount(account *AccountDTO, expiration time.Time) (string, error)
}

type AccountsDomain interface {
	ListAccounts(ctx context.Context) ([]AccountDTO, error)
	GetAccountByUsername(ctx context.Context, username string) (*AccountDTO, error)
	CreateAccount(ctx context.Context, account AccountDTO) (*AccountDTO, error)
	UpdateAccount(ctx context.Context, account AccountDTO) (*AccountDTO, error)
	DeleteAccount(ctx context.Context, id int) error
}

type ArchiverDomain interface {
	DownloadBookmarkArchive(book BookmarkDTO) (*BookmarkDTO, error)
	GetBookmarkArchive(book *BookmarkDTO) (*warc.Archive, error)
}

type StorageDomain interface {
	Stat(name string) (fs.FileInfo, error)
	FS() afero.Fs
	FileExists(path string) bool
	DirExists(path string) bool
	WriteData(dst string, data []byte) error
	WriteFile(dst string, src *os.File) error
}

type TagsDomain interface {
	ListTags(ctx context.Context, opts ListTagsOptions) ([]TagDTO, error)
	CreateTag(ctx context.Context, tag TagDTO) (TagDTO, error)
	GetTag(ctx context.Context, id int) (TagDTO, error)
	UpdateTag(ctx context.Context, tag TagDTO) (TagDTO, error)
	DeleteTag(ctx context.Context, id int) error
	TagExists(ctx context.Context, id int) (bool, error)
}

// FoldersDomain manages the per-user nested folders and the assignment of
// bookmarks to them. Every method is scoped to the requesting user so that
// folders (and the bookmarks inside them) of other accounts are never
// visible or mutable.
type FoldersDomain interface {
	// ListFolders returns the folders owned by userID. When parentID is
	// non-nil only the direct children of that folder are listed (0 means
	// the root); otherwise the whole tree is returned.
	ListFolders(ctx context.Context, userID DBID, parentID *DBID) ([]FolderDTO, error)
	// GetFolder returns a single folder, failing with ErrFolderNotFound
	// when the folder does not exist or belongs to another user.
	GetFolder(ctx context.Context, userID, folderID DBID) (*FolderDTO, error)
	// CreateFolder creates a folder owned by userID.
	CreateFolder(ctx context.Context, folder Folder) (*Folder, error)
	// UpdateFolder renames and/or moves a folder.
	UpdateFolder(ctx context.Context, userID DBID, folder Folder) (*Folder, error)
	// DeleteFolder removes a folder using the given strategy for its
	// bookmarks. With FolderDeleteStrategyMove the destination folder ID
	// must be provided.
	DeleteFolder(ctx context.Context, userID, folderID DBID, strategy string, destinationID DBID) error
	// MoveBookmark assigns a bookmark to a folder (0 detaches it to the
	// root). Cross-user assignments are rejected.
	MoveBookmark(ctx context.Context, userID DBID, bookmarkID int, folderID DBID) error
}
