package database

import (
	"context"
	"fmt"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/jmoiron/sqlx"
)

// CreateFolder creates a new folder owned by the given user, using
// LastInsertId to retrieve the generated AUTO_INCREMENT value.
func (db *MySQLDatabase) CreateFolder(ctx context.Context, folder model.Folder) (*model.Folder, error) {
	if folder.Name == "" {
		return nil, model.ErrFolderInvalidName
	}
	if err := db.validateFolderParent(ctx, folder.UserID, folder.ParentID); err != nil {
		return nil, err
	}

	query, args := db.buildFolderInsert(folder)

	var newID int64
	if err := db.withTx(ctx, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("failed to create folder: %w", err)
		}
		newID, err = result.LastInsertId()
		if err != nil {
			return fmt.Errorf("failed to get folder ID: %w", err)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	folder.ID = model.DBID(newID)
	return &folder, nil
}
