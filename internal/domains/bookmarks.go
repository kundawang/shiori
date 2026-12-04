package domains

import (
	"context"
	"fmt"

	"github.com/go-shiori/shiori/internal/core"
	"github.com/go-shiori/shiori/internal/model"
)

type BookmarksDomain struct {
	deps model.Dependencies
}

func (d *BookmarksDomain) HasEbook(b *model.BookmarkDTO) bool {
	ebookPath := model.GetEbookPath(b)
	return d.deps.Domains().Storage().FileExists(ebookPath)
}

func (d *BookmarksDomain) HasArchive(b *model.BookmarkDTO) bool {
	archivePath := model.GetArchivePath(b)
	return d.deps.Domains().Storage().FileExists(archivePath)
}

func (d *BookmarksDomain) HasThumbnail(b *model.BookmarkDTO) bool {
	thumbnailPath := model.GetThumbnailPath(b)
	return d.deps.Domains().Storage().FileExists(thumbnailPath)
}

func (d *BookmarksDomain) GetBookmark(ctx context.Context, id model.DBID) (*model.BookmarkDTO, error) {
	bookmark, exists, err := d.deps.Database().GetBookmark(ctx, int(id), "")
	if err != nil {
		return nil, fmt.Errorf("failed to get bookmark: %w", err)
	}

	if !exists {
		return nil, model.ErrBookmarkNotFound
	}

	// The list path trusts the persisted flags for performance, but a single
	// bookmark fetch is cheap to verify, so use it to self-heal stale state
	// caused by files disappearing from storage outside of shiori.
	actualArchive := d.HasArchive(&bookmark)
	actualEbook := d.HasEbook(&bookmark)
	if bookmark.HasArchive != actualArchive || bookmark.HasEbook != actualEbook {
		if err := d.deps.Database().UpdateBookmarkAvailability(ctx, bookmark.ID, actualArchive, actualEbook); err != nil {
			return nil, fmt.Errorf("failed to update bookmark availability: %w", err)
		}
		bookmark.HasArchive = actualArchive
		bookmark.HasEbook = actualEbook
	}

	return &bookmark, nil
}

func (d *BookmarksDomain) GetBookmarks(ctx context.Context, ids []int) ([]model.BookmarkDTO, error) {
	var bookmarks []model.BookmarkDTO
	for _, id := range ids {
		bookmark, exists, err := d.deps.Database().GetBookmark(ctx, id, "")
		if err != nil {
			return nil, fmt.Errorf("failed to get bookmark %d: %w", id, err)
		}
		if !exists {
			continue
		}

		// Trust the persisted availability flags: statting every file of every
		// bookmark is what made large listings slow on remote storage.
		bookmarks = append(bookmarks, bookmark)
	}
	return bookmarks, nil
}

// SyncBookmarkAvailability checks the storage for the bookmark's archive and
// ebook, persists the actual availability and returns the updated bookmark.
// It is the single place that reconciles the database flags with the files on
// disk after generation, deletion or rebuild.
func (d *BookmarksDomain) SyncBookmarkAvailability(ctx context.Context, id model.DBID) (*model.BookmarkDTO, error) {
	bookmark, exists, err := d.deps.Database().GetBookmark(ctx, int(id), "")
	if err != nil {
		return nil, fmt.Errorf("failed to get bookmark: %w", err)
	}
	if !exists {
		return nil, model.ErrBookmarkNotFound
	}

	hasArchive := d.HasArchive(&bookmark)
	hasEbook := d.HasEbook(&bookmark)

	if bookmark.HasArchive != hasArchive || bookmark.HasEbook != hasEbook {
		if err := d.deps.Database().UpdateBookmarkAvailability(ctx, bookmark.ID, hasArchive, hasEbook); err != nil {
			return nil, fmt.Errorf("failed to update bookmark availability: %w", err)
		}
		bookmark.HasArchive = hasArchive
		bookmark.HasEbook = hasEbook
	}

	return &bookmark, nil
}

// ReconcileBookmarkAvailability walks all bookmarks in batches and makes the
// persisted has_archive/has_ebook flags match the files actually in storage.
// Used once after the schema upgrade to backfill existing libraries, and can
// be re-run to repair stale state after files have been lost outside shiori.
func (d *BookmarksDomain) ReconcileBookmarkAvailability(ctx context.Context, batchSize int) error {
	if batchSize <= 0 {
		batchSize = 100
	}

	offset := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		bookmarks, err := d.deps.Database().GetBookmarks(ctx, model.DBGetBookmarksOptions{
			Limit:  batchSize,
			Offset: offset,
		})
		if err != nil {
			return fmt.Errorf("failed to fetch bookmarks for reconciliation: %w", err)
		}
		if len(bookmarks) == 0 {
			return nil
		}

		for i := range bookmarks {
			bookmark := &bookmarks[i]
			hasArchive := d.HasArchive(bookmark)
			hasEbook := d.HasEbook(bookmark)

			if bookmark.HasArchive != hasArchive || bookmark.HasEbook != hasEbook {
				if err := d.deps.Database().UpdateBookmarkAvailability(ctx, bookmark.ID, hasArchive, hasEbook); err != nil {
					return fmt.Errorf("failed to reconcile bookmark %d availability: %w", bookmark.ID, err)
				}
			}
		}

		if len(bookmarks) < batchSize {
			return nil
		}
		offset += batchSize
	}
}

func (d *BookmarksDomain) UpdateBookmarkCache(ctx context.Context, bookmark model.BookmarkDTO, keepMetadata bool, skipExist bool) (*model.BookmarkDTO, error) {
	// Download data from internet
	content, contentType, err := core.DownloadBookmark(bookmark.URL)
	if err != nil {
		return nil, fmt.Errorf("failed to download bookmark: %w", err)
	}
	defer content.Close()

	// Check if we should skip existing ebook
	if skipExist && bookmark.CreateEbook {
		ebookPath := model.GetEbookPath(&bookmark)
		if d.deps.Domains().Storage().FileExists(ebookPath) {
			bookmark.CreateEbook = false
			bookmark.HasEbook = true
		}
	}

	// Process the bookmark
	request := core.ProcessRequest{
		DataDir:     d.deps.Config().Storage.DataDir,
		Bookmark:    bookmark,
		Content:     content,
		ContentType: contentType,
		KeepTitle:   keepMetadata,
		KeepExcerpt: keepMetadata,
	}

	processedBookmark, _, err := core.ProcessBookmark(d.deps, request)
	if err != nil {
		// Processing may have partially failed (e.g. ebook generation failed
		// but the archive exists). Reconcile the flags from the actual files
		// so a failed generation cannot leave stale state behind.
		if _, syncErr := d.SyncBookmarkAvailability(ctx, model.DBID(bookmark.ID)); syncErr != nil {
			d.deps.Logger().WithError(syncErr).
				Errorf("failed to sync availability for bookmark %d", bookmark.ID)
		}
		return nil, fmt.Errorf("failed to process bookmark: %w", err)
	}

	// Persist the availability based on the actual files in storage rather
	// than the in-memory flags ProcessBookmark only ever sets to true.
	hasArchive := d.HasArchive(&processedBookmark)
	hasEbook := d.HasEbook(&processedBookmark)
	processedBookmark.HasArchive = hasArchive
	processedBookmark.HasEbook = hasEbook

	if err := d.deps.Database().UpdateBookmarkAvailability(ctx, processedBookmark.ID, hasArchive, hasEbook); err != nil {
		return nil, fmt.Errorf("failed to update bookmark availability: %w", err)
	}

	return &processedBookmark, nil
}

// BulkUpdateBookmarkTags updates tags for multiple bookmarks using tag IDs
func (d *BookmarksDomain) BulkUpdateBookmarkTags(ctx context.Context, bookmarkIDs []int, tagIDs []int) error {
	if len(bookmarkIDs) == 0 {
		return nil
	}

	// Call the database method directly
	err := d.deps.Database().BulkUpdateBookmarkTags(ctx, bookmarkIDs, tagIDs)
	if err != nil {
		return fmt.Errorf("failed to update bookmark tags: %w", err)
	}

	return nil
}

// AddTagToBookmark adds a tag to a bookmark
func (d *BookmarksDomain) AddTagToBookmark(ctx context.Context, bookmarkID int, tagID int) error {
	// Check if bookmark exists
	exists, err := d.BookmarkExists(ctx, bookmarkID)
	if err != nil {
		return err
	}
	if !exists {
		return model.ErrBookmarkNotFound
	}

	// Check if tag exists
	exists, err = d.deps.Domains().Tags().TagExists(ctx, tagID)
	if err != nil {
		return err
	}
	if !exists {
		return model.ErrTagNotFound
	}

	// Add tag to bookmark
	return d.deps.Database().AddTagToBookmark(ctx, bookmarkID, tagID)
}

// RemoveTagFromBookmark removes a tag from a bookmark
func (d *BookmarksDomain) RemoveTagFromBookmark(ctx context.Context, bookmarkID int, tagID int) error {
	// Check if bookmark exists
	exists, err := d.BookmarkExists(ctx, bookmarkID)
	if err != nil {
		return err
	}
	if !exists {
		return model.ErrBookmarkNotFound
	}

	// Check if tag exists
	exists, err = d.deps.Domains().Tags().TagExists(ctx, tagID)
	if err != nil {
		return err
	}
	if !exists {
		return model.ErrTagNotFound
	}

	// Remove tag from bookmark
	return d.deps.Database().RemoveTagFromBookmark(ctx, bookmarkID, tagID)
}

// BookmarkExists checks if a bookmark with the given ID exists
func (d *BookmarksDomain) BookmarkExists(ctx context.Context, id int) (bool, error) {
	return d.deps.Database().BookmarkExists(ctx, id)
}

func NewBookmarksDomain(deps model.Dependencies) *BookmarksDomain {
	return &BookmarksDomain{
		deps: deps,
	}
}
