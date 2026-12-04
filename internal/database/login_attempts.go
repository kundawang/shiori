package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/huandu/go-sqlbuilder"
	"github.com/jmoiron/sqlx"
)

// GetLoginAttempt returns the stored failed login counter for the given
// (username, ip) identity. It returns model.ErrNotFound when no record is
// stored.
func (db *dbbase) GetLoginAttempt(ctx context.Context, username, ip string) (*model.LoginAttempt, error) {
	query := db.WriterDB().Rebind(`SELECT username, ip, failures, last_failed_at
		FROM login_attempt
		WHERE username = ? AND ip = ?`)

	attempt := model.LoginAttempt{}
	if err := db.WriterDB().GetContext(ctx, &attempt, query, username, ip); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("failed to fetch login attempt: %w", err)
	}

	return &attempt, nil
}

// recordLoginFailureTx atomically increments the failed login counter for
// the given identity inside tx. When no row exists, or the previous failure
// is older than the configured window, the counter restarts at one. Running
// inside a single transaction with a dialect specific upsert makes the
// increment safe against concurrent requests, including requests handled by
// different Shiori instances sharing the same database.
func (db *dbbase) recordLoginFailureTx(ctx context.Context, tx *sqlx.Tx, opts model.DBLoginAttemptsOptions) (*model.LoginAttempt, error) {
	windowStart := opts.Now.Add(-opts.Window)

	upsert, err := db.loginFailureUpsert(tx.Rebind)
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, upsert,
		opts.Username, opts.IP, opts.Now, windowStart, opts.Now,
	); err != nil {
		return nil, fmt.Errorf("failed to record login failure: %w", err)
	}

	query := tx.Rebind(`SELECT username, ip, failures, last_failed_at
		FROM login_attempt
		WHERE username = ? AND ip = ?`)

	attempt := model.LoginAttempt{}
	if err := tx.GetContext(ctx, &attempt, query, opts.Username, opts.IP); err != nil {
		return nil, fmt.Errorf("failed to fetch updated login attempt: %w", err)
	}

	return &attempt, nil
}

// RecordLoginFailure runs recordLoginFailureTx inside a new transaction.
func (db *dbbase) RecordLoginFailure(ctx context.Context, opts model.DBLoginAttemptsOptions) (*model.LoginAttempt, error) {
	tx, err := db.WriterDB().BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	attempt, err := db.recordLoginFailureTx(ctx, tx, opts)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit login failure: %w", err)
	}

	return attempt, nil
}

// loginFailureUpsert returns the parameterized upsert statement used to
// increment a failed login counter. The statement uses "?" placeholders and
// is rebound to the engine's placeholder style through rebind. Placeholders
// in order are: username, ip, now, windowStart, now.
func (db *dbbase) loginFailureUpsert(rebind func(string) string) (string, error) {
	switch db.flavor {
	case sqlbuilder.SQLite:
		return rebind(`
			INSERT INTO login_attempt (username, ip, failures, last_failed_at)
			VALUES (?, ?, 1, ?)
			ON CONFLICT (username, ip) DO UPDATE SET
				failures = CASE WHEN login_attempt.last_failed_at < ? THEN 1 ELSE login_attempt.failures + 1 END,
				last_failed_at = ?`), nil
	case sqlbuilder.PostgreSQL:
		return rebind(`
			INSERT INTO login_attempt (username, ip, failures, last_failed_at)
			VALUES (?, ?, 1, ?)
			ON CONFLICT (username, ip) DO UPDATE SET
				failures = CASE WHEN login_attempt.last_failed_at < ? THEN 1 ELSE login_attempt.failures + 1 END,
				last_failed_at = ?`), nil
	case sqlbuilder.MySQL:
		return rebind(`
			INSERT INTO login_attempt (username, ip, failures, last_failed_at)
			VALUES (?, ?, 1, ?)
			ON DUPLICATE KEY UPDATE
				failures = IF(last_failed_at < ?, 1, failures + 1),
				last_failed_at = ?`), nil
	default:
		return "", fmt.Errorf("unsupported database flavor for login attempts: %v", db.flavor)
	}
}

// ResetLoginAttempts deletes the failed login counter for the given identity.
// A missing row is not an error.
func (db *dbbase) ResetLoginAttempts(ctx context.Context, username, ip string) error {
	query := db.WriterDB().Rebind(`DELETE FROM login_attempt WHERE username = ? AND ip = ?`)
	if _, err := db.WriterDB().ExecContext(ctx, query, username, ip); err != nil {
		return fmt.Errorf("failed to reset login attempts: %w", err)
	}
	return nil
}
