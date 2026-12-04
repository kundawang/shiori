package database

import (
	"context"

	"github.com/go-shiori/shiori/internal/model"
)

func (db *PGDatabase) GetLoginAttempt(ctx context.Context, username, ip string) (*model.LoginAttempt, error) {
	return db.dbbase.GetLoginAttempt(ctx, username, ip)
}

func (db *PGDatabase) RecordLoginFailure(ctx context.Context, opts model.DBLoginAttemptsOptions) (*model.LoginAttempt, error) {
	return db.dbbase.RecordLoginFailure(ctx, opts)
}

func (db *PGDatabase) ResetLoginAttempts(ctx context.Context, username, ip string) error {
	return db.dbbase.ResetLoginAttempts(ctx, username, ip)
}
