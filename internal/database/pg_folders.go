package database

import (
	"context"
	"fmt"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/jmoiron/sqlx"
)

// CreateFolder creates a new folder owned by the given user, using the
// PostgreSQL RETURNING clause to retrieve the generated ID.
func (db *PGDatabase) CreateFolder(ctx context.Context, folder model.Folder) (*model.Folder, error) {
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
		if err := tx.QueryRowxContext(ctx, query, args...).Scan(&newID); err != nil {
			return fmt.Errorf("failed to create folder: %w", err)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	folder.ID = newID
	return &folder, nil
}
