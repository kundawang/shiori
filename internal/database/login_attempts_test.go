package database

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/stretchr/testify/require"
)

func testLoginAttempts(t *testing.T, db model.DB) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	window := 15 * time.Minute

	opts := func(now time.Time) model.DBLoginAttemptsOptions {
		return model.DBLoginAttemptsOptions{
			Username: "alice",
			IP:       "8.8.8.8",
			Window:   window,
			Now:      now,
		}
	}

	// No counter exists yet.
	_, err := db.GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.ErrorIs(t, err, model.ErrNotFound)

	// First failure creates the row starting at one.
	attempt, err := db.RecordLoginFailure(ctx, opts(base))
	require.NoError(t, err)
	require.Equal(t, 1, attempt.Failures)
	require.Equal(t, base, attempt.LastFailedAt.UTC())

	// Subsequent failures increment.
	for i := 2; i <= 4; i++ {
		attempt, err = db.RecordLoginFailure(ctx, opts(base.Add(time.Duration(i)*time.Second)))
		require.NoError(t, err)
		require.Equal(t, i, attempt.Failures)
	}

	// Identities are isolated by (username, ip).
	other, err := db.RecordLoginFailure(ctx, model.DBLoginAttemptsOptions{
		Username: "alice",
		IP:       "9.9.9.9",
		Window:   window,
		Now:      base,
	})
	require.NoError(t, err)
	require.Equal(t, 1, other.Failures)

	other, err = db.RecordLoginFailure(ctx, model.DBLoginAttemptsOptions{
		Username: "bob",
		IP:       "8.8.8.8",
		Window:   window,
		Now:      base,
	})
	require.NoError(t, err)
	require.Equal(t, 1, other.Failures)

	// After the window elapses (measured from the most recent failure) the
	// counter restarts at one instead of growing forever, and the timestamp
	// is refreshed.
	expired := base.Add(window).Add(time.Minute)
	attempt, err = db.RecordLoginFailure(ctx, opts(expired))
	require.NoError(t, err)
	require.Equal(t, 1, attempt.Failures)
	require.Equal(t, expired, attempt.LastFailedAt.UTC())

	// A reset removes the row; missing rows are not an error.
	require.NoError(t, db.ResetLoginAttempts(ctx, "alice", "8.8.8.8"))
	_, err = db.GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.ErrorIs(t, err, model.ErrNotFound)
	require.NoError(t, db.ResetLoginAttempts(ctx, "alice", "8.8.8.8"))

	// The other identities are untouched.
	other, err = db.GetLoginAttempt(ctx, "alice", "9.9.9.9")
	require.NoError(t, err)
	require.Equal(t, 1, other.Failures)
	other, err = db.GetLoginAttempt(ctx, "bob", "8.8.8.8")
	require.NoError(t, err)
	require.Equal(t, 1, other.Failures)
}

func testLoginAttemptsConcurrent(t *testing.T, db model.DB) {
	ctx := context.TODO()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

	const goroutines = 30
	var wg sync.WaitGroup
	wg.Add(goroutines)
	start := make(chan struct{})
	errs := make(chan error, goroutines)

	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			<-start
			_, err := db.RecordLoginFailure(ctx, model.DBLoginAttemptsOptions{
				Username: "alice",
				IP:       "8.8.8.8",
				Window:   15 * time.Minute,
				Now:      now,
			})
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	// Every concurrent failure is counted exactly once: nothing is lost to
	// races between separate connections or processes sharing the database.
	attempt, err := db.GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.NoError(t, err)
	require.Equal(t, goroutines, attempt.Failures)
}
