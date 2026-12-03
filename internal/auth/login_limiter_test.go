package auth

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoginRateLimiterAllow(t *testing.T) {
	t.Run("allows up to max failures then locks", func(t *testing.T) {
		limiter := NewLoginRateLimiter(3, time.Minute)

		for i := 1; i <= 3; i++ {
			require.True(t, limiter.Allow("user", "1.1.1.1"), "attempt %d should be allowed", i)
			require.Equal(t, i, limiter.Failures("user", "1.1.1.1"))
		}

		require.True(t, limiter.Locked("user", "1.1.1.1"))
		require.False(t, limiter.Allow("user", "1.1.1.1"))
		// Rejected attempts do not consume further slots
		require.Equal(t, 3, limiter.Failures("user", "1.1.1.1"))
	})

	t.Run("cooldown expires and counter restarts", func(t *testing.T) {
		current := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		limiter := NewLoginRateLimiter(2, time.Minute)
		limiter.SetClock(func() time.Time { return current })

		require.True(t, limiter.Allow("user", "1.1.1.1"))
		require.True(t, limiter.Allow("user", "1.1.1.1"))
		require.True(t, limiter.Locked("user", "1.1.1.1"))
		require.False(t, limiter.Allow("user", "1.1.1.1"))

		// Still locked right before the cooldown ends
		current = current.Add(59 * time.Second)
		require.False(t, limiter.Allow("user", "1.1.1.1"))

		// Once the cooldown elapses a fresh window starts
		current = current.Add(2 * time.Second)
		require.False(t, limiter.Locked("user", "1.1.1.1"))
		require.True(t, limiter.Allow("user", "1.1.1.1"))
		require.Equal(t, 1, limiter.Failures("user", "1.1.1.1"))
	})

	t.Run("success resets only that identity", func(t *testing.T) {
		limiter := NewLoginRateLimiter(3, time.Minute)

		require.True(t, limiter.Allow("user", "1.1.1.1"))
		require.True(t, limiter.Allow("user", "1.1.1.1"))
		require.True(t, limiter.Allow("user", "2.2.2.2"))
		require.True(t, limiter.Allow("other", "1.1.1.1"))

		limiter.RecordSuccess("user", "1.1.1.1")

		require.Equal(t, 0, limiter.Failures("user", "1.1.1.1"))
		require.Equal(t, 1, limiter.Failures("user", "2.2.2.2"))
		require.Equal(t, 1, limiter.Failures("other", "1.1.1.1"))
	})

	t.Run("identities are independent", func(t *testing.T) {
		limiter := NewLoginRateLimiter(1, time.Minute)

		require.True(t, limiter.Allow("user", "1.1.1.1"))
		require.True(t, limiter.Locked("user", "1.1.1.1"))

		// Same username from another source and another username from the
		// same source are both still allowed
		require.True(t, limiter.Allow("user", "2.2.2.2"))
		require.True(t, limiter.Allow("other", "1.1.1.1"))
	})

	t.Run("concurrent attempts cannot exceed the threshold", func(t *testing.T) {
		const maxFailures = 10
		limiter := NewLoginRateLimiter(maxFailures, time.Minute)

		var wg sync.WaitGroup
		allowed := make(chan bool, 100)
		for i := 0; i < 100; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				allowed <- limiter.Allow("user", "1.1.1.1")
			}()
		}
		wg.Wait()
		close(allowed)

		count := 0
		for ok := range allowed {
			if ok {
				count++
			}
		}
		require.Equal(t, maxFailures, count)
		require.Equal(t, maxFailures, limiter.Failures("user", "1.1.1.1"))
		require.True(t, limiter.Locked("user", "1.1.1.1"))
	})

	t.Run("disabled limiter always allows", func(t *testing.T) {
		for _, limiter := range []*LoginRateLimiter{
			NewLoginRateLimiter(0, time.Minute),
			NewLoginRateLimiter(3, 0),
			NewLoginRateLimiter(-1, time.Minute),
		} {
			require.False(t, limiter.Enabled())
			for i := 0; i < 10; i++ {
				require.True(t, limiter.Allow("user", "1.1.1.1"))
			}
			limiter.RecordSuccess("user", "1.1.1.1")
			require.Equal(t, 0, limiter.Failures("user", "1.1.1.1"))
		}
	})
}
