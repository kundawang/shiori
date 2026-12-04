package database

import (
	"context"

	"github.com/go-shiori/shiori/internal/model"
)

func (db *MySQLDatabase) GetLoginAttempt(ctx context.Context, username, ip string) (*model.LoginAttempt, error) {
	return db.dbbase.GetLoginAttempt(ctx, username, ip)
}

func (db *MySQLDatabase) RecordLoginFailure(ctx context.Context, opts model.DBLoginAttemptsOptions) (*model.LoginAttempt, error) {
	return db.dbbase.RecordLoginFailure(ctx, opts)
}

func (db *MySQLDatabase) ResetLoginAttempts(ctx context.Context, username, ip string) error {
	return db.dbbase.ResetLoginAttempts(ctx, username, ip)
}
