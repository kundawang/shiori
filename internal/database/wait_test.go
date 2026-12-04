package database

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// fakeDB is a no-op model.DB implementation used to identify the database
// returned by a fake connector without touching a real database.
type fakeDB struct {
	model.DB
}

func testWaitLogger() *logrus.Logger {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	return logger
}

func TestWaitForDatabase(t *testing.T) {
	t.Run("succeeds after two failures", func(t *testing.T) {
		var attempts atomic.Int32
		wantDB := &fakeDB{}

		connect := func(ctx context.Context) (model.DB, error) {
			if attempts.Add(1) <= 2 {
				return nil, errors.New("connection refused")
			}
			return wantDB, nil
		}

		started := time.Now()
		db, err := WaitForDatabase(context.Background(), testWaitLogger(), WaitForDatabaseConfig{
			Timeout:         5 * time.Second,
			InitialInterval: 20 * time.Millisecond,
			MaxInterval:     50 * time.Millisecond,
		}, connect, nil)
		elapsed := time.Since(started)

		require.NoError(t, err)
		require.Same(t, wantDB, db)
		require.EqualValues(t, 3, attempts.Load(), "expected exactly three connection attempts")
		// Two failures means waiting initial(20ms) + backoff(40ms) between attempts
		require.GreaterOrEqual(t, elapsed, 60*time.Millisecond)
	})

	t.Run("retries failed pre-migration checks", func(t *testing.T) {
		var connectAttempts, checkAttempts atomic.Int32
		wantDB := &fakeDB{}

		connect := func(ctx context.Context) (model.DB, error) {
			connectAttempts.Add(1)
			return wantDB, nil
		}
		check := func(ctx context.Context, db model.DB) error {
			if checkAttempts.Add(1) <= 2 {
				return errors.New("database is still starting up")
			}
			return nil
		}

		db, err := WaitForDatabase(context.Background(), testWaitLogger(), WaitForDatabaseConfig{
			Timeout:         5 * time.Second,
			InitialInterval: 10 * time.Millisecond,
			MaxInterval:     20 * time.Millisecond,
		}, connect, check)

		require.NoError(t, err)
		require.Same(t, wantDB, db)
		require.EqualValues(t, 3, connectAttempts.Load())
		require.EqualValues(t, 3, checkAttempts.Load())
	})

	t.Run("times out with a diagnosable error when the database never comes up", func(t *testing.T) {
		var attempts atomic.Int32

		connect := func(ctx context.Context) (model.DB, error) {
			attempts.Add(1)
			return nil, errors.New("connection refused")
		}

		started := time.Now()
		db, err := WaitForDatabase(context.Background(), testWaitLogger(), WaitForDatabaseConfig{
			Timeout:         120 * time.Millisecond,
			InitialInterval: 30 * time.Millisecond,
			MaxInterval:     50 * time.Millisecond,
		}, connect, nil)
		elapsed := time.Since(started)

		require.Nil(t, db)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrWaitForDatabaseTimeout)
		require.NotErrorIs(t, err, context.Canceled)
		require.GreaterOrEqual(t, attempts.Load(), int32(2), "expected several attempts before giving up")
		require.GreaterOrEqual(t, elapsed, 120*time.Millisecond)
		// The error must carry diagnostics: attempt count and the last error
		require.Contains(t, err.Error(), "attempts")
		require.Contains(t, err.Error(), "connection refused")
	})

	t.Run("stops waiting when the context is cancelled", func(t *testing.T) {
		var attempts atomic.Int32

		connect := func(ctx context.Context) (model.DB, error) {
			attempts.Add(1)
			return nil, errors.New("connection refused")
		}

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(80 * time.Millisecond)
			cancel()
		}()

		started := time.Now()
		db, err := WaitForDatabase(ctx, testWaitLogger(), WaitForDatabaseConfig{
			Timeout:         time.Minute, // would only fire long after the cancellation
			InitialInterval: 30 * time.Millisecond,
			MaxInterval:     50 * time.Millisecond,
		}, connect, nil)
		elapsed := time.Since(started)

		require.Nil(t, db)
		require.Error(t, err)
		require.ErrorIs(t, err, context.Canceled)
		require.NotErrorIs(t, err, ErrWaitForDatabaseTimeout)
		require.GreaterOrEqual(t, attempts.Load(), int32(1))
		require.Less(t, elapsed, 30*time.Second, "cancellation should interrupt the wait promptly")
	})

	t.Run("cancellation interrupts an in-flight attempt", func(t *testing.T) {
		connect := func(ctx context.Context) (model.DB, error) {
			<-ctx.Done() // simulate a connection attempt blocked on the network
			return nil, ctx.Err()
		}

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		db, err := WaitForDatabase(ctx, testWaitLogger(), WaitForDatabaseConfig{
			Timeout:         time.Minute,
			InitialInterval: 10 * time.Millisecond,
			MaxInterval:     10 * time.Millisecond,
		}, connect, nil)

		require.Nil(t, db)
		require.ErrorIs(t, err, context.Canceled)
		require.NotErrorIs(t, err, ErrWaitForDatabaseTimeout)
	})

	t.Run("timeout bounds a stuck connection attempt", func(t *testing.T) {
		connect := func(ctx context.Context) (model.DB, error) {
			select {} // stuck forever, ignoring the context (e.g. dropped SYN packets)
		}

		started := time.Now()
		db, err := WaitForDatabase(context.Background(), testWaitLogger(), WaitForDatabaseConfig{
			Timeout:         100 * time.Millisecond,
			InitialInterval: 10 * time.Millisecond,
			MaxInterval:     10 * time.Millisecond,
		}, connect, nil)

		require.Nil(t, db)
		require.ErrorIs(t, err, ErrWaitForDatabaseTimeout)
		require.Less(t, time.Since(started), 10*time.Second, "a stuck attempt must not block past the timeout")
	})

	t.Run("cancellation interrupts a stuck connection attempt", func(t *testing.T) {
		connect := func(ctx context.Context) (model.DB, error) {
			select {} // stuck forever, ignoring the context
		}

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(60 * time.Millisecond)
			cancel()
		}()

		started := time.Now()
		db, err := WaitForDatabase(ctx, testWaitLogger(), WaitForDatabaseConfig{
			Timeout:         time.Minute,
			InitialInterval: 10 * time.Millisecond,
			MaxInterval:     10 * time.Millisecond,
		}, connect, nil)

		require.Nil(t, db)
		require.ErrorIs(t, err, context.Canceled)
		require.NotErrorIs(t, err, ErrWaitForDatabaseTimeout)
		require.Less(t, time.Since(started), 10*time.Second, "a stuck attempt must not block a shutdown")
	})

	t.Run("applies defaults for non-positive intervals", func(t *testing.T) {
		cfg := WaitForDatabaseConfig{}.withDefaults()
		require.Equal(t, DefaultWaitForDatabaseInitialInterval, cfg.InitialInterval)
		require.Equal(t, DefaultWaitForDatabaseMaxInterval, cfg.MaxInterval)

		cfg = WaitForDatabaseConfig{InitialInterval: time.Second, MaxInterval: time.Millisecond}.withDefaults()
		require.Equal(t, time.Second, cfg.MaxInterval, "max interval must never be lower than the initial interval")
	})
}
