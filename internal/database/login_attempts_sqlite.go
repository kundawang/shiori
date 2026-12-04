package database

import (
	"context"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/jmoiron/sqlx"
)

func (db *SQLiteDatabase) GetLoginAttempt(ctx context.Context, username, ip string) (*model.LoginAttempt, error) {
	return db.dbbase.GetLoginAttempt(ctx, username, ip)
}

func (db *SQLiteDatabase) RecordLoginFailure(ctx context.Context, opts model.DBLoginAttemptsOptions) (*model.LoginAttempt, error) {
	var attempt *model.LoginAttempt
	err := db.withTxRetry(ctx, func(tx *sqlx.Tx) error {
		var recordErr error
		attempt, recordErr = db.recordLoginFailureTx(ctx, tx, opts)
		return recordErr
	})
	return attempt, err
}

func (db *SQLiteDatabase) ResetLoginAttempts(ctx context.Context, username, ip string) error {
	return db.dbbase.ResetLoginAttempts(ctx, username, ip)
}
