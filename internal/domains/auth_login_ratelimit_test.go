package domains_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/domains"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

const (
	rateLimitMaxTries = 3
	rateLimitWindow   = 15 * time.Minute
	rateLimitCooldown = 5 * time.Minute
)

func newRateLimitedAuthDomain(t *testing.T, now *time.Time) (*domains.AuthDomain, model.Dependencies) {
	t.Helper()
	ctx := context.TODO()
	logger := logrus.New()
	cfg, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	cfg.Http.LoginRateLimitEnabled = true
	cfg.Http.LoginRateLimitMaxTries = rateLimitMaxTries
	cfg.Http.LoginRateLimitWindow = rateLimitWindow
	cfg.Http.LoginRateLimitCooldown = rateLimitCooldown

	domain := domains.NewAuthDomain(deps)
	domain.SetNow(func() time.Time { return *now })
	return domain, deps
}

func TestAuthDomainLoginRateLimitBlocksAfterThreshold(t *testing.T) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := base
	domain, _ := newRateLimitedAuthDomain(t, &now)

	// The first failures stay below the threshold.
	for i := 1; i < rateLimitMaxTries; i++ {
		attempt, err := domain.RecordLoginFailure(ctx, "alice", "203.0.113.7", now)
		require.NoError(t, err)
		require.Equal(t, i, attempt.Failures)

		blocked, err := domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
		require.NoError(t, err)
		require.False(t, blocked)
	}

	// The failure reaching the threshold triggers the cooldown.
	attempt, err := domain.RecordLoginFailure(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.Equal(t, rateLimitMaxTries, attempt.Failures)

	blocked, err := domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.True(t, blocked)
}

func TestAuthDomainLoginRateLimitIsolatedPerSource(t *testing.T) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := base
	domain, _ := newRateLimitedAuthDomain(t, &now)

	sourceA := "203.0.113.7"
	sourceB := "198.51.100.22"

	// Exhaust the budget of source A.
	for i := 0; i < rateLimitMaxTries; i++ {
		_, err := domain.RecordLoginFailure(ctx, "alice", sourceA, now)
		require.NoError(t, err)
	}

	blockedA, err := domain.IsLoginBlocked(ctx, "alice", sourceA, now)
	require.NoError(t, err)
	require.True(t, blockedA)

	// Source B keeps its own independent counter.
	blockedB, err := domain.IsLoginBlocked(ctx, "alice", sourceB, now)
	require.NoError(t, err)
	require.False(t, blockedB)

	// A different username at source A is also independent.
	blockedOtherUser, err := domain.IsLoginBlocked(ctx, "bob", sourceA, now)
	require.NoError(t, err)
	require.False(t, blockedOtherUser)
}

func TestAuthDomainLoginRateLimitCooldownExpires(t *testing.T) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := base
	domain, _ := newRateLimitedAuthDomain(t, &now)

	for i := 0; i < rateLimitMaxTries; i++ {
		_, err := domain.RecordLoginFailure(ctx, "alice", "203.0.113.7", now)
		require.NoError(t, err)
	}

	blocked, err := domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.True(t, blocked)

	// One second before the cooldown ends: still blocked.
	now = base.Add(rateLimitCooldown - time.Second)
	blocked, err = domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.True(t, blocked)

	// After the cooldown but still inside the window: the cooldown has
	// elapsed, so logins are accepted again while the counter persists.
	now = base.Add(rateLimitCooldown)
	blocked, err = domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.False(t, blocked)
}

func TestAuthDomainLoginRateLimitWindowResetsCounter(t *testing.T) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := base
	domain, deps := newRateLimitedAuthDomain(t, &now)

	for i := 0; i < rateLimitMaxTries; i++ {
		_, err := domain.RecordLoginFailure(ctx, "alice", "203.0.113.7", now)
		require.NoError(t, err)
	}

	// Once the whole window has expired the stale counter is removed and the
	// identity starts from zero again.
	now = base.Add(rateLimitWindow)
	blocked, err := domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.False(t, blocked)

	_, err = deps.Database().GetLoginAttempt(ctx, "alice", "203.0.113.7")
	require.ErrorIs(t, err, model.ErrNotFound)

	attempt, err := domain.RecordLoginFailure(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.Equal(t, 1, attempt.Failures)
}

func TestAuthDomainLoginRateLimitSuccessResetsOnlyIdentity(t *testing.T) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := base
	domain, deps := newRateLimitedAuthDomain(t, &now)

	for i := 0; i < rateLimitMaxTries; i++ {
		_, err := domain.RecordLoginFailure(ctx, "alice", "203.0.113.7", now)
		require.NoError(t, err)
	}
	// A second identity with failures that must survive the reset.
	otherAttempt, err := domain.RecordLoginFailure(ctx, "alice", "198.51.100.22", now)
	require.NoError(t, err)
	require.Equal(t, 1, otherAttempt.Failures)

	require.NoError(t, domain.ResetLoginAttempts(ctx, "alice", "203.0.113.7"))

	// Reset identity has no counter anymore.
	_, err = deps.Database().GetLoginAttempt(ctx, "alice", "203.0.113.7")
	require.ErrorIs(t, err, model.ErrNotFound)
	blocked, err := domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.False(t, blocked)

	// The other identity is untouched.
	attempt, err := deps.Database().GetLoginAttempt(ctx, "alice", "198.51.100.22")
	require.NoError(t, err)
	require.Equal(t, 1, attempt.Failures)
}

func TestAuthDomainLoginRateLimitUnknownAccountSharesCounter(t *testing.T) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := base
	domain, deps := newRateLimitedAuthDomain(t, &now)

	// Failures for an account that will never be created are still counted.
	for i := 0; i < rateLimitMaxTries; i++ {
		_, err := domain.RecordLoginFailure(ctx, "ghost", "203.0.113.7", now)
		require.NoError(t, err)
	}

	blocked, err := domain.IsLoginBlocked(ctx, "ghost", "203.0.113.7", now)
	require.NoError(t, err)
	require.True(t, blocked)

	attempt, err := deps.Database().GetLoginAttempt(ctx, "ghost", "203.0.113.7")
	require.NoError(t, err)
	require.Equal(t, rateLimitMaxTries, attempt.Failures)
}

func TestAuthDomainLoginRateLimitConcurrentFailuresCannotBypassThreshold(t *testing.T) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := base
	domain, deps := newRateLimitedAuthDomain(t, &now)

	const concurrentRequests = 40
	var wg sync.WaitGroup
	wg.Add(concurrentRequests)
	start := make(chan struct{})

	for i := 0; i < concurrentRequests; i++ {
		go func() {
			defer wg.Done()
			<-start
			_, err := domain.RecordLoginFailure(ctx, "alice", "203.0.113.7", now)
			if err != nil {
				t.Errorf("unexpected error recording failure: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	// Atomic upserts mean no increment was lost: the counter equals the
	// number of concurrent failed requests.
	attempt, err := deps.Database().GetLoginAttempt(ctx, "alice", "203.0.113.7")
	require.NoError(t, err)
	require.Equal(t, concurrentRequests, attempt.Failures, "no concurrent failure was lost")

	blocked, err := domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.True(t, blocked)
}

func TestAuthDomainLoginRateLimitDisabled(t *testing.T) {
	ctx := context.TODO()
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := base
	domain, deps := newRateLimitedAuthDomain(t, &now)
	deps.Config().Http.LoginRateLimitEnabled = false

	for i := 0; i < rateLimitMaxTries+2; i++ {
		attempt, err := domain.RecordLoginFailure(ctx, "alice", "203.0.113.7", now)
		require.NoError(t, err)
		require.Equal(t, 1, attempt.Failures)
	}

	blocked, err := domain.IsLoginBlocked(ctx, "alice", "203.0.113.7", now)
	require.NoError(t, err)
	require.False(t, blocked)
	require.NoError(t, domain.ResetLoginAttempts(ctx, "alice", "203.0.113.7"))
}
