package database

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/huandu/go-sqlbuilder"
	"github.com/jmoiron/sqlx"
)

// nullifyID converts an application-level folder ID, where 0 means root,
// into a nullable SQL value where NULL means root.
func nullifyID(id model.DBID) any {
	if id == 0 {
		return nil
	}
	return int(id)
}

// derefNullID converts a nullable SQL folder ID into the application-level
// representation where 0 means root.
func derefNullID(value sql.NullInt64) model.DBID {
	if !value.Valid {
		return 0
	}
	return model.DBID(value.Int64)
}

// validateFolderParent checks that a non-root parent folder exists and is
// owned by the same user as the folder being created or moved.
func (db *dbbase) validateFolderParent(ctx context.Context, userID, parentID model.DBID) error {
	if parentID == 0 {
		return nil
	}

	parent, exists, err := db.getFolderRow(ctx, parentID)
	if err != nil {
		return fmt.Errorf("failed to fetch parent folder: %w", err)
	}
	if !exists {
		return model.ErrFolderInvalidParent
	}
	if parent.UserID != userID {
		return model.ErrFolderInvalidParent
	}

	return nil
}

// buildFolderInsert prepares the dialect agnostic insert statement for a
// folder row. The returned query still has to be adapted for the dialect
// specific ID retrieval (RETURNING vs LastInsertId).
func (db *dbbase) buildFolderInsert(folder model.Folder) (string, []any) {
	sb := db.Flavor().NewInsertBuilder()
	sb.InsertInto("folder")
	sb.Cols("user_id", "parent_id", "name")
	sb.Values(int(folder.UserID), nullifyID(folder.ParentID), folder.Name)

	query, args := sb.Build()
	return db.WriterDB().Rebind(query), args
}

// CreateFolder creates a new folder owned by the given user.
// A parentID of 0 places the folder at the user's root. Any non-zero parent
// must exist and belong to the same user.
func (db *SQLiteDatabase) CreateFolder(ctx context.Context, folder model.Folder) (*model.Folder, error) {
	if folder.Name == "" {
		return nil, model.ErrFolderInvalidName
	}
	if err := db.validateFolderParent(ctx, folder.UserID, folder.ParentID); err != nil {
		return nil, err
	}

	query, args := db.buildFolderInsert(folder)
	query += " RETURNING id"

	var newID model.DBID
	if err := db.withTx(ctx, func(tx *sqlx.Tx) error {
		return tx.QueryRowxContext(ctx, query, args...).Scan(&newID)
	}); err != nil {
		return nil, fmt.Errorf("failed to create folder: %w", err)
	}

	folder.ID = newID
	return &folder, nil
}

// UpdateFolder updates the name and/or parent of a folder. It rejects parent
// changes that would move the folder under another user's folder or that
// would create a cycle in the tree.
func (db *dbbase) UpdateFolder(ctx context.Context, folder model.Folder) (*model.Folder, error) {
	if folder.Name == "" {
		return nil, model.ErrFolderInvalidName
	}

	current, exists, err := db.getFolderRow(ctx, folder.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch folder: %w", err)
	}
	if !exists {
		return nil, model.ErrFolderNotFound
	}

	// The owner of a folder cannot change.
	folder.UserID = current.UserID

	if folder.ParentID != 0 {
		// A folder cannot be its own parent.
		if folder.ParentID == folder.ID {
			return nil, model.ErrFolderCycle
		}

		parent, parentExists, err := db.getFolderRow(ctx, folder.ParentID)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch parent folder: %w", err)
		}
		if !parentExists {
			return nil, model.ErrFolderInvalidParent
		}
		if parent.UserID != current.UserID {
			return nil, model.ErrFolderInvalidParent
		}

		// Reject the move if the new parent is the folder itself or one of
		// its descendants, which would create a cycle.
		subtree, err := db.getFolderSubtree(ctx, folder.ID)
		if err != nil {
			return nil, err
		}
		for _, descendantID := range subtree {
			if descendantID == folder.ParentID {
				return nil, model.ErrFolderCycle
			}
		}
	}

	updateSb := db.Flavor().NewUpdateBuilder()
	updateSb.Update("folder")
	updateSb.Set(
		updateSb.Assign("name", folder.Name),
		updateSb.Assign("parent_id", nullifyID(folder.ParentID)),
	)
	updateSb.Where(updateSb.Equal("id", int(folder.ID)))

	updateQuery, updateArgs := updateSb.Build()
	updateQuery = db.WriterDB().Rebind(updateQuery)

	if err := db.withTx(ctx, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, updateQuery, updateArgs...)
		if err != nil {
			return fmt.Errorf("failed to update folder: %w", err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows == 0 {
			return model.ErrFolderNotFound
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return &folder, nil
}

// folderRow is the raw database representation of a folder, using nullable
// types for the optional parent relation.
type folderRow struct {
	ID       model.DBID    `db:"id"`
	UserID   model.DBID    `db:"user_id"`
	ParentID sql.NullInt64 `db:"parent_id"`
	Name     string        `db:"name"`
}

func (row folderRow) toFolder() model.Folder {
	return model.Folder{
		ID:       row.ID,
		UserID:   row.UserID,
		ParentID: derefNullID(row.ParentID),
		Name:     row.Name,
	}
}

// getFolderRow fetches a single folder row by ID.
func (db *dbbase) getFolderRow(ctx context.Context, id model.DBID) (model.Folder, bool, error) {
	sb := db.Flavor().NewSelectBuilder()
	sb.Select("id", "user_id", "parent_id", "name")
	sb.From("folder")
	sb.Where(sb.Equal("id", int(id)))

	query, args := sb.Build()
	query = db.ReaderDB().Rebind(query)

	row := folderRow{}
	err := db.ReaderDB().GetContext(ctx, &row, query, args...)
	if err != nil {
		if err == sql.ErrNoRows {
			return model.Folder{}, false, nil
		}
		return model.Folder{}, false, fmt.Errorf("failed to get folder: %w", err)
	}

	return row.toFolder(), true, nil
}

// GetFolder fetches a folder by its ID together with its counters.
func (db *dbbase) GetFolder(ctx context.Context, id model.DBID) (*model.FolderDTO, bool, error) {
	sb := db.Flavor().NewSelectBuilder()
	sb.Select(
		"f.id", "f.user_id", "f.parent_id", "f.name",
		"COUNT(DISTINCT b.id) AS bookmark_count",
		"COUNT(DISTINCT child.id) AS child_count",
	)
	sb.From("folder f")
	sb.JoinWithOption(sqlbuilder.LeftJoin, "bookmark b", "b.folder_id = f.id")
	sb.JoinWithOption(sqlbuilder.LeftJoin, "folder child", "child.parent_id = f.id")
	sb.Where(sb.Equal("f.id", int(id)))
	sb.GroupBy("f.id", "f.user_id", "f.parent_id", "f.name")

	query, args := sb.Build()
	query = db.ReaderDB().Rebind(query)

	type folderDTORow struct {
		folderRow
		BookmarkCount int64 `db:"bookmark_count"`
		ChildCount    int64 `db:"child_count"`
	}

	row := folderDTORow{}
	err := db.ReaderDB().GetContext(ctx, &row, query, args...)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("failed to get folder: %w", err)
	}

	return &model.FolderDTO{
		Folder:        row.toFolder(),
		BookmarkCount: row.BookmarkCount,
		ChildCount:    row.ChildCount,
	}, true, nil
}

// GetFolders lists the folders owned by the given user. When parentID is
// nil the whole tree is returned; otherwise only direct children of that
// folder (with 0 representing the root) are returned.
func (db *dbbase) GetFolders(ctx context.Context, userID model.DBID, parentID *model.DBID) ([]model.FolderDTO, error) {
	sb := db.Flavor().NewSelectBuilder()
	sb.Select(
		"f.id", "f.user_id", "f.parent_id", "f.name",
		"COUNT(DISTINCT b.id) AS bookmark_count",
		"COUNT(DISTINCT child.id) AS child_count",
	)
	sb.From("folder f")
	sb.JoinWithOption(sqlbuilder.LeftJoin, "bookmark b", "b.folder_id = f.id")
	sb.JoinWithOption(sqlbuilder.LeftJoin, "folder child", "child.parent_id = f.id")
	sb.Where(sb.Equal("f.user_id", int(userID)))

	if parentID != nil {
		if *parentID == 0 {
			sb.Where(sb.IsNull("f.parent_id"))
		} else {
			sb.Where(sb.Equal("f.parent_id", int(*parentID)))
		}
	}

	sb.GroupBy("f.id", "f.user_id", "f.parent_id", "f.name")
	sb.OrderBy("f.name")

	query, args := sb.Build()
	query = db.ReaderDB().Rebind(query)

	type folderDTORow struct {
		folderRow
		BookmarkCount int64 `db:"bookmark_count"`
		ChildCount    int64 `db:"child_count"`
	}

	rows := []folderDTORow{}
	if err := db.ReaderDB().SelectContext(ctx, &rows, query, args...); err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to list folders: %w", err)
	}

	folders := make([]model.FolderDTO, 0, len(rows))
	for _, row := range rows {
		folders = append(folders, model.FolderDTO{
			Folder:        row.toFolder(),
			BookmarkCount: row.BookmarkCount,
			ChildCount:    row.ChildCount,
		})
	}

	return folders, nil
}

// getFolderSubtree returns the ID of the given folder and all its
// descendants, walking the parent relation iteratively.
func (db *dbbase) getFolderSubtree(ctx context.Context, folderID model.DBID) ([]model.DBID, error) {
	result := []model.DBID{folderID}
	frontier := []model.DBID{folderID}

	for len(frontier) > 0 {
		args := make([]any, len(frontier))
		for i, id := range frontier {
			args[i] = int(id)
		}

		sb := db.Flavor().NewSelectBuilder()
		sb.Select("id")
		sb.From("folder")
		sb.Where(sb.In("parent_id", args...))

		query, queryArgs := sb.Build()
		query = db.ReaderDB().Rebind(query)

		children := []model.DBID{}
		if err := db.ReaderDB().SelectContext(ctx, &children, query, queryArgs...); err != nil && err != sql.ErrNoRows {
			return nil, fmt.Errorf("failed to fetch folder subtree: %w", err)
		}

		result = append(result, children...)
		frontier = children
	}

	return result, nil
}

// GetFolderSubtree is the exported wrapper around getFolderSubtree.
func (db *dbbase) GetFolderSubtree(ctx context.Context, folderID model.DBID) ([]model.DBID, error) {
	return db.getFolderSubtree(ctx, folderID)
}

// DeleteFolder removes a folder and all its descendants. The strategy
// decides what happens to the bookmarks contained in the removed folders:
//   - keep: bookmarks are detached, ending up at the root;
//   - move: bookmarks are attached to destinationID (same user);
//   - recursive: bookmarks are deleted together with the folders.
func (db *dbbase) DeleteFolder(ctx context.Context, folderID model.DBID, strategy string, destinationID model.DBID) error {
	if !model.IsValidFolderDeleteStrategy(strategy) {
		return model.ErrInvalidDeleteStrategy
	}

	target, exists, err := db.getFolderRow(ctx, folderID)
	if err != nil {
		return err
	}
	if !exists {
		return model.ErrFolderNotFound
	}

	if strategy == model.FolderDeleteStrategyMove && destinationID != 0 {
		destination, destinationExists, err := db.getFolderRow(ctx, destinationID)
		if err != nil {
			return err
		}
		if !destinationExists {
			return model.ErrFolderInvalidParent
		}
		if destination.UserID != target.UserID {
			return model.ErrFolderInvalidParent
		}

		// Moving into a subtree that is about to be deleted would leave the
		// bookmarks without a home, so reject it as a cyclic operation.
		subtree, err := db.getFolderSubtree(ctx, folderID)
		if err != nil {
			return err
		}
		for _, id := range subtree {
			if id == destinationID {
				return model.ErrFolderCycle
			}
		}
	}

	subtree, err := db.getFolderSubtree(ctx, folderID)
	if err != nil {
		return err
	}
	subtreeArgs := make([]any, len(subtree))
	for i, id := range subtree {
		subtreeArgs[i] = int(id)
	}

	return db.withTx(ctx, func(tx *sqlx.Tx) error {
		// Fetch the bookmarks living in any of the removed folders so that
		// recursive deletion can clean their content and tag relations too.
		bookmarkSelectSb := db.Flavor().NewSelectBuilder()
		bookmarkSelectSb.Select("id")
		bookmarkSelectSb.From("bookmark")
		bookmarkSelectSb.Where(bookmarkSelectSb.In("folder_id", subtreeArgs...))

		bookmarkQuery, bookmarkArgs := bookmarkSelectSb.Build()
		bookmarkQuery = tx.Rebind(bookmarkQuery)

		bookmarkIDs := []int{}
		if err := tx.SelectContext(ctx, &bookmarkIDs, bookmarkQuery, bookmarkArgs...); err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("failed to fetch bookmarks of deleted folders: %w", err)
		}

		switch strategy {
		case model.FolderDeleteStrategyRecursive:
			if len(bookmarkIDs) > 0 {
				idsArgs := make([]any, len(bookmarkIDs))
				for i, id := range bookmarkIDs {
					idsArgs[i] = id
				}

				for _, table := range []string{"bookmark_content", "bookmark_tag", "bookmark"} {
					idColumn := "bookmark_id"
					if table == "bookmark" || table == "bookmark_content" {
						idColumn = "id"
						if table == "bookmark_content" {
							idColumn = "docid"
						}
					}

					deleteSb := db.Flavor().NewDeleteBuilder()
					deleteSb.DeleteFrom(table)
					deleteSb.Where(deleteSb.In(idColumn, idsArgs...))

					deleteQuery, deleteArgs := deleteSb.Build()
					deleteQuery = tx.Rebind(deleteQuery)

					if _, err := tx.ExecContext(ctx, deleteQuery, deleteArgs...); err != nil {
						return fmt.Errorf("failed to delete bookmarks from %s: %w", table, err)
					}
				}
			}
		case model.FolderDeleteStrategyMove:
			updateSb := db.Flavor().NewUpdateBuilder()
			updateSb.Update("bookmark")
			updateSb.Set(updateSb.Assign("folder_id", nullifyID(destinationID)))
			updateSb.Where(updateSb.In("folder_id", subtreeArgs...))

			updateQuery, updateArgs := updateSb.Build()
			updateQuery = tx.Rebind(updateQuery)

			if _, err := tx.ExecContext(ctx, updateQuery, updateArgs...); err != nil {
				return fmt.Errorf("failed to move bookmarks: %w", err)
			}
		default: // FolderDeleteStrategyKeep -> detach to root.
			updateSb := db.Flavor().NewUpdateBuilder()
			updateSb.Update("bookmark")
			updateSb.Set(updateSb.Assign("folder_id", nil))
			updateSb.Where(updateSb.In("folder_id", subtreeArgs...))

			updateQuery, updateArgs := updateSb.Build()
			updateQuery = tx.Rebind(updateQuery)

			if _, err := tx.ExecContext(ctx, updateQuery, updateArgs...); err != nil {
				return fmt.Errorf("failed to detach bookmarks: %w", err)
			}
		}

		// Remove the folders themselves, deepest relations first. The
		// self-referential foreign key may cascade, but deleting explicitly
		// keeps the behavior identical across database engines.
		deleteFolderSb := db.Flavor().NewDeleteBuilder()
		deleteFolderSb.DeleteFrom("folder")
		deleteFolderSb.Where(deleteFolderSb.In("id", subtreeArgs...))

		deleteFolderQuery, deleteFolderArgs := deleteFolderSb.Build()
		deleteFolderQuery = tx.Rebind(deleteFolderQuery)

		if _, err := tx.ExecContext(ctx, deleteFolderQuery, deleteFolderArgs...); err != nil {
			return fmt.Errorf("failed to delete folders: %w", err)
		}

		return nil
	})
}

// FolderExists checks if a folder with the given ID exists.
func (db *dbbase) FolderExists(ctx context.Context, folderID model.DBID) (bool, error) {
	sb := db.Flavor().NewSelectBuilder()
	sb.Select("1")
	sb.From("folder")
	sb.Where(sb.Equal("id", int(folderID)))
	sb.Limit(1)

	query, args := sb.Build()
	query = db.ReaderDB().Rebind(query)

	var exists int
	err := db.ReaderDB().QueryRowContext(ctx, query, args...).Scan(&exists)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, fmt.Errorf("failed to check if folder exists: %w", err)
	}

	return true, nil
}

// UpdateBookmarkFolder moves a bookmark into the given folder. A folderID
// of 0 moves the bookmark to the root. Non-zero folders must exist and be
// owned by the same user as the folder currently holding the bookmark, when
// any; callers additionally enforce ownership at the domain layer.
func (db *dbbase) UpdateBookmarkFolder(ctx context.Context, bookmarkID int, folderID model.DBID) error {
	if folderID != 0 {
		_, exists, err := db.getFolderRow(ctx, folderID)
		if err != nil {
			return err
		}
		if !exists {
			return model.ErrFolderNotFound
		}
	}

	updateSb := db.Flavor().NewUpdateBuilder()
	updateSb.Update("bookmark")
	updateSb.Set(updateSb.Assign("folder_id", nullifyID(folderID)))
	updateSb.Where(updateSb.Equal("id", bookmarkID))

	query, args := updateSb.Build()
	query = db.WriterDB().Rebind(query)

	return db.withTx(ctx, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("failed to update bookmark folder: %w", err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows == 0 {
			return model.ErrBookmarkNotFound
		}
		return nil
	})
}
