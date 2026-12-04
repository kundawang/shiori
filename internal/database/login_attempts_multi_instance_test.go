//go:build test_sqlite_only

package database

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/stretchr/testify/require"
)

// TestLoginAttemptsSharedAcrossInstances simulates two Shiori instances
// connected to the same shared database. Each instance owns its own
// connection pool, yet the failure counter must be shared and concurrent
// failures must not lose any increment.
func TestLoginAttemptsSharedAcrossInstances(t *testing.T) {
	ctx := context.TODO()
	tmpDir, err := os.MkdirTemp("", "")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(tmpDir) })

	dbPath := filepath.Join(tmpDir, "shiori.db")

	instanceOne, err := OpenSQLiteDatabase(ctx, dbPath)
	require.NoError(t, err)
	require.NoError(t, instanceOne.Migrate(ctx))
	t.Cleanup(func() { instanceOne.WriterDB().Close() })

	// A second, fully independent handle on the same database file, just like
	// another process would open.
	instanceTwo, err := OpenSQLiteDatabase(ctx, dbPath)
	require.NoError(t, err)
	require.NoError(t, instanceTwo.Migrate(ctx))
	t.Cleanup(func() { instanceTwo.WriterDB().Close() })

	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	fail := func(db model.DB) error {
		_, err := db.RecordLoginFailure(ctx, model.DBLoginAttemptsOptions{
			Username: "alice",
			IP:       "8.8.8.8",
			Window:   15 * time.Minute,
			Now:      now,
		})
		return err
	}

	// A failure written by instance one is immediately visible to instance
	// two: there is a single shared counter, not an in-memory per-process one.
	require.NoError(t, fail(instanceOne))
	attempt, err := instanceTwo.GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.NoError(t, err)
	require.Equal(t, 1, attempt.Failures)

	require.NoError(t, fail(instanceTwo))
	attempt, err = instanceOne.GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.NoError(t, err)
	require.Equal(t, 2, attempt.Failures)

	// Hammer the same identity concurrently from both "instances".
	const perInstance = 20
	var wg sync.WaitGroup
	wg.Add(perInstance * 2)
	start := make(chan struct{})
	errs := make(chan error, perInstance*2)

	run := func(db model.DB) {
		defer wg.Done()
		<-start
		errs <- fail(db)
	}
	for i := 0; i < perInstance; i++ {
		go run(instanceOne)
		go run(instanceTwo)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	// The two initial failures plus every concurrent one are counted once.
	attempt, err = instanceOne.GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.NoError(t, err)
	require.Equal(t, 2+perInstance*2, attempt.Failures)

	// A reset through one instance is observed by the other.
	require.NoError(t, instanceOne.ResetLoginAttempts(ctx, "alice", "8.8.8.8"))
	_, err = instanceTwo.GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.ErrorIs(t, err, model.ErrNotFound)
}
