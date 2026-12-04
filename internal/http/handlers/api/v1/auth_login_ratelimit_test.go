package api_v1

import (
	"context"
	"net/http"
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
	handlerMaxTries = 3
	handlerWindow   = 15 * time.Minute
	handlerCooldown = 5 * time.Minute
)

// newRateLimitedLoginDeps builds dependencies with login rate limiting
// enabled and a frozen clock shared by handler and assertions.
func newRateLimitedLoginDeps(t *testing.T) (*time.Time, *domains.AuthDomain, model.Dependencies) {
	t.Helper()
	ctx := context.Background()
	logger := logrus.New()
	cfg, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	cfg.Http.LoginRateLimitEnabled = true
	cfg.Http.LoginRateLimitMaxTries = handlerMaxTries
	cfg.Http.LoginRateLimitWindow = handlerWindow
	cfg.Http.LoginRateLimitCooldown = handlerCooldown

	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	domain := domains.NewAuthDomain(deps)
	domain.SetNow(func() time.Time { return now })
	deps.Domains().SetAuth(domain)

	return &now, domain, deps
}

func loginBody(username, password string) string {
	return `{"username": "` + username + `", "password": "` + password + `"}`
}

func TestHandleLoginRateLimitCooldownThenSuccess(t *testing.T) {
	ctx := context.Background()
	now, domain, deps := newRateLimitedLoginDeps(t)

	_, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "alice",
		Password: "correct-horse",
	})
	require.NoError(t, err)

	wrongBody := loginBody("alice", "bad-password")
	sourceA := testutil.WithRemoteAddr("8.8.8.8:51234")
	sourceB := testutil.WithRemoteAddr("9.9.9.9:44112")

	// Below the threshold: source A gets ordinary bad-credential responses.
	for i := 0; i < handlerMaxTries-1; i++ {
		w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
			testutil.WithBody(wrongBody), sourceA)
		require.Equal(t, http.StatusBadRequest, w.Code)
	}

	// The request reaching the threshold is still a normal 400: the lock
	// only applies to subsequent requests.
	w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
		testutil.WithBody(wrongBody), sourceA)
	require.Equal(t, http.StatusBadRequest, w.Code)

	attempt, err := deps.Database().GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.NoError(t, err)
	require.Equal(t, handlerMaxTries, attempt.Failures)

	// From now on source A is blocked with 429, even presenting the right
	// password: credential checking never happens during cooldown.
	for i := 0; i < 2; i++ {
		w = testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
			testutil.WithBody(loginBody("alice", "correct-horse")), sourceA)
		require.Equal(t, http.StatusTooManyRequests, w.Code)
	}

	// Counter did not move while blocked.
	attempt, err = deps.Database().GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.NoError(t, err)
	require.Equal(t, handlerMaxTries, attempt.Failures)

	// A second source keeps a separate counter and can log in successfully.
	w = testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
		testutil.WithBody(loginBody("alice", "correct-horse")), sourceB)
	require.Equal(t, http.StatusOK, w.Code)
	testutil.NewTestResponseFromRecorder(w).AssertMessageJSONKeyValue(t, "token", func(t *testing.T, value any) {
		require.NotEmpty(t, value)
	})

	// Successful login from source B only reset source B's identity; source A
	// is still blocked.
	w = testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
		testutil.WithBody(loginBody("alice", "correct-horse")), sourceA)
	require.Equal(t, http.StatusTooManyRequests, w.Code)

	// Advance the clock past the cooldown: the correct password now works.
	*now = now.Add(handlerCooldown)
	w = testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
		testutil.WithBody(loginBody("alice", "correct-horse")), sourceA)
	require.Equal(t, http.StatusOK, w.Code)

	// Success reset that identity's counter.
	blocked, err := domain.IsLoginBlocked(ctx, "alice", "8.8.8.8", *now)
	require.NoError(t, err)
	require.False(t, blocked)
	_, err = deps.Database().GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.ErrorIs(t, err, model.ErrNotFound)
}

func TestHandleLoginRateLimitUnknownAccountSameExternalResponse(t *testing.T) {
	now, _, deps := newRateLimitedLoginDeps(t)
	sourceA := testutil.WithRemoteAddr("8.8.8.8:51234")
	body := loginBody("ghost", "whatever")

	// Unknown and known accounts produce the same bad-credential response
	// before the threshold.
	for i := 0; i < handlerMaxTries; i++ {
		w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
			testutil.WithBody(body), sourceA)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Contains(t, w.Body.String(), "username or password do not match")
	}

	// After the threshold the unknown account is blocked like any other.
	w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
		testutil.WithBody(body), sourceA)
	require.Equal(t, http.StatusTooManyRequests, w.Code)

	// The cooldown response is identical regardless of whether the account
	// exists: compare with a blocked existing account on another identity.
	_, err := deps.Domains().Accounts().CreateAccount(context.Background(), model.AccountDTO{
		Username: "bob",
		Password: "secret",
	})
	require.NoError(t, err)
	sourceB := testutil.WithRemoteAddr("9.9.9.9:44112")
	for i := 0; i < handlerMaxTries; i++ {
		testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
			testutil.WithBody(loginBody("bob", "wrong")), sourceB)
	}
	blockedExisting := testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
		testutil.WithBody(loginBody("bob", "wrong")), sourceB)
	require.Equal(t, http.StatusTooManyRequests, blockedExisting.Code)
	require.Equal(t, w.Body.String(), blockedExisting.Body.String())
	require.Equal(t, w.Code, blockedExisting.Code)

	// After the window expires the identity gets fresh attempts instead of
	// staying locked forever.
	*now = now.Add(handlerWindow)
	w = testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
		testutil.WithBody(body), sourceA)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHandleLoginRateLimitConcurrentRequests(t *testing.T) {
	ctx := context.Background()
	_, _, deps := newRateLimitedLoginDeps(t)

	_, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "alice",
		Password: "correct-horse",
	})
	require.NoError(t, err)

	const total = 30
	var wg sync.WaitGroup
	wg.Add(total)
	start := make(chan struct{})
	statuses := make(chan int, total)

	for i := 0; i < total; i++ {
		go func() {
			defer wg.Done()
			<-start
			w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
				testutil.WithBody(loginBody("alice", "bad-password")),
				testutil.WithRemoteAddr("8.8.8.8:51234"))
			statuses <- w.Code
		}()
	}
	close(start)
	wg.Wait()
	close(statuses)

	badRequests := 0
	blockedRequests := 0
	for status := range statuses {
		switch status {
		case http.StatusBadRequest:
			badRequests++
		case http.StatusTooManyRequests:
			blockedRequests++
		default:
			t.Fatalf("unexpected status code: %d", status)
		}
	}

	// Atomic upserts guarantee no failed request was lost: the counter holds
	// exactly one increment per failed credential check, and every response
	// was either a normal bad-credential response or a cooldown rejection.
	attempt, err := deps.Database().GetLoginAttempt(ctx, "alice", "8.8.8.8")
	require.NoError(t, err)
	require.Equal(t, badRequests, attempt.Failures, "counter matches the failed requests exactly, nothing lost under concurrency")
	require.Equal(t, total, badRequests+blockedRequests)

	// Once the burst settles the identity is locked: further attempts cannot
	// reach credential checking even with the correct password.
	w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
		testutil.WithBody(loginBody("alice", "correct-horse")),
		testutil.WithRemoteAddr("8.8.8.8:51234"))
	require.Equal(t, http.StatusTooManyRequests, w.Code)
}

func TestHandleLoginRateLimitDoesNotAffectTokenAuth(t *testing.T) {
	ctx := context.Background()
	_, _, deps := newRateLimitedLoginDeps(t)

	account, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "alice",
		Password: "correct-horse",
	})
	require.NoError(t, err)

	// Exhaust the login budget for one identity.
	sourceA := testutil.WithRemoteAddr("8.8.8.8:51234")
	for i := 0; i < handlerMaxTries; i++ {
		testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
			testutil.WithBody(loginBody("alice", "bad-password")), sourceA)
	}

	// API token validation on /auth/me is unaffected by the password login
	// counter.
	w := testutil.PerformRequest(deps, HandleGetMe, "GET", "/me",
		testutil.WithAccount(account))
	require.Equal(t, http.StatusOK, w.Code)

	// And refresh works with an existing session as well.
	w = testutil.PerformRequest(deps, HandleRefreshToken, "POST", "/refresh",
		testutil.WithAccount(account))
	require.Equal(t, http.StatusAccepted, w.Code)
}
