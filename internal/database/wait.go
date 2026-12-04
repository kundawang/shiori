package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/sirupsen/logrus"
)

// ErrWaitForDatabaseTimeout is returned when the database did not become ready
// within the configured timeout while running in wait-for-database mode.
var ErrWaitForDatabaseTimeout = errors.New("timed out waiting for database to become ready")

// Default values used by the wait-for-database startup mode.
const (
	DefaultWaitForDatabaseTimeout         = time.Minute
	DefaultWaitForDatabaseInitialInterval = 500 * time.Millisecond
	DefaultWaitForDatabaseMaxInterval     = 5 * time.Second
)

// WaitForDatabaseConfig configures the bounded wait-for-database startup mode.
type WaitForDatabaseConfig struct {
	// Timeout bounds the total time spent waiting for the database. If zero or
	// negative, no timeout is applied and only context cancellation stops the wait.
	Timeout time.Duration
	// InitialInterval is the backoff interval used after the first failed attempt.
	InitialInterval time.Duration
	// MaxInterval caps the exponential backoff interval between attempts.
	MaxInterval time.Duration
}

// withDefaults returns a copy of the configuration with sane defaults applied.
func (cfg WaitForDatabaseConfig) withDefaults() WaitForDatabaseConfig {
	if cfg.InitialInterval <= 0 {
		cfg.InitialInterval = DefaultWaitForDatabaseInitialInterval
	}
	if cfg.MaxInterval <= 0 {
		cfg.MaxInterval = DefaultWaitForDatabaseMaxInterval
	}
	if cfg.MaxInterval < cfg.InitialInterval {
		cfg.MaxInterval = cfg.InitialInterval
	}
	return cfg
}

// ConnectFunc establishes a database connection, returning a ready-to-use model.DB.
type ConnectFunc func(ctx context.Context) (model.DB, error)

// CheckFunc performs a pre-migration check against a connected database.
type CheckFunc func(ctx context.Context, db model.DB) error

// PingCheck is the default pre-migration check: it pings both the writer and the
// reader connections to make sure the database is actually reachable.
func PingCheck(ctx context.Context, db model.DB) error {
	if err := db.WriterDB().PingContext(ctx); err != nil {
		return fmt.Errorf("writer ping failed: %w", err)
	}
	if err := db.ReaderDB().PingContext(ctx); err != nil {
		return fmt.Errorf("reader ping failed: %w", err)
	}
	return nil
}

// attemptResult carries the outcome of a single connect+check attempt.
type attemptResult struct {
	db  model.DB
	err error
}

// WaitForDatabase keeps trying to connect to the database (and run the
// pre-migration check against it) with an exponential backoff until it succeeds,
// the configured timeout elapses or the context is cancelled (e.g. by a shutdown
// signal).
//
// Each attempt runs in its own goroutine so a stuck connection attempt (e.g. a
// driver silently dropping packets instead of refusing the connection) cannot
// block the wait past its timeout or a cancellation.
//
// On success it returns the connected database. On timeout it returns an error
// wrapping ErrWaitForDatabaseTimeout with diagnostic information (attempt count,
// elapsed time and last error). On context cancellation it returns an error
// wrapping the context error.
func WaitForDatabase(ctx context.Context, logger *logrus.Logger, cfg WaitForDatabaseConfig, connect ConnectFunc, check CheckFunc) (model.DB, error) {
	cfg = cfg.withDefaults()

	waitCtx := ctx
	cancel := func() {}
	if cfg.Timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, cfg.Timeout)
	}
	defer cancel()

	started := time.Now()
	interval := cfg.InitialInterval
	attempts := 0
	var lastErr error

	logger.WithFields(logrus.Fields{
		"timeout":          cfg.Timeout,
		"initial_interval": cfg.InitialInterval,
		"max_interval":     cfg.MaxInterval,
	}).Info("waiting for database to become ready")

loop:
	for {
		attempts++

		// Run the attempt in a goroutine: a connect stuck on the network must
		// not prevent the wait from honoring its timeout or a shutdown signal.
		// The channel is buffered so a late attempt never leaks the goroutine.
		resultCh := make(chan attemptResult, 1)
		go func() {
			db, err := connect(waitCtx)
			if err == nil && check != nil {
				err = check(waitCtx, db)
			}
			resultCh <- attemptResult{db: db, err: err}
		}()

		var result attemptResult
		select {
		case result = <-resultCh:
		case <-waitCtx.Done():
			// Keep the last genuine connection error for diagnostics if there is one
			if lastErr == nil {
				lastErr = waitCtx.Err()
			}
			break loop
		}

		if result.err == nil {
			logger.WithFields(logrus.Fields{
				"attempts": attempts,
				"elapsed":  time.Since(started).Round(time.Millisecond),
			}).Info("database is ready")
			return result.db, nil
		}
		lastErr = result.err

		// The attempt itself may have observed the cancellation/timeout.
		if waitCtx.Err() != nil {
			break
		}

		logger.WithError(result.err).WithFields(logrus.Fields{
			"attempt":    attempts,
			"retry_in":   interval,
			"elapsed":    time.Since(started).Round(time.Millisecond),
			"timeout_in": cfg.Timeout,
		}).Warn("database is not ready yet, retrying")

		timer := time.NewTimer(interval)
		select {
		case <-waitCtx.Done():
			timer.Stop()
		case <-timer.C:
		}

		// Exponential backoff, capped at the configured maximum interval.
		interval *= 2
		if interval > cfg.MaxInterval {
			interval = cfg.MaxInterval
		}
	}

	// Distinguish an external cancellation (e.g. shutdown signal) from a timeout.
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("database wait interrupted after %d attempts over %s: %w",
			attempts, time.Since(started).Round(time.Millisecond), err)
	}

	return nil, fmt.Errorf("%w after %d attempts over %s: last error: %v",
		ErrWaitForDatabaseTimeout, attempts, time.Since(started).Round(time.Millisecond), lastErr)
}
