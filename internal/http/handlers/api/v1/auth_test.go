package api_v1

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/dependencies"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestHandleLogin(t *testing.T) {
	logger := logrus.New()
	// _, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	t.Run("invalid json payload", func(t *testing.T) {
		ctx := context.Background()
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		body := `{"username":}`
		w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login", testutil.WithBody(body))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("missing username", func(t *testing.T) {
		ctx := context.Background()
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		body := `{"password": "test"}`
		w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login", testutil.WithBody(body))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("missing password", func(t *testing.T) {
		ctx := context.Background()
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		body := `{"username": "test"}`
		w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login", testutil.WithBody(body))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("invalid credentials", func(t *testing.T) {
		ctx := context.Background()
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		body := `{"username": "test", "password": "wrong"}`
		w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login", testutil.WithBody(body))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("successful login", func(t *testing.T) {
		ctx := context.Background()
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

		account := testutil.GetValidAccount().ToDTO()
		account.Password = "test"
		_, err := deps.Domains().Accounts().CreateAccount(context.Background(), account)
		require.NoError(t, err)

		body := `{
			"username": "test",
			"password": "test",
			"remember_me": true
		}`
		w := testutil.PerformRequest(deps, HandleLogin, "POST", "/login", testutil.WithBody(body))
		require.Equal(t, http.StatusOK, w.Code)

		response := testutil.NewTestResponseFromRecorder(w)
		response.AssertOk(t)
		response.AssertMessageJSONKeyValue(t, "token", func(t *testing.T, value any) {
			require.NotEmpty(t, value)
		})
		response.AssertMessageJSONKeyValue(t, "expires", func(t *testing.T, value any) {
			require.NotEmpty(t, value)
		})
	})
}

func TestHandleLoginRateLimit(t *testing.T) {
	logger := logrus.New()

	setup := func(t *testing.T, maxFailures, cooldown string) *dependencies.Dependencies {
		t.Helper()
		t.Setenv("SHIORI_HTTP_LOGIN_MAX_FAILURES", maxFailures)
		t.Setenv("SHIORI_HTTP_LOGIN_COOLDOWN", cooldown)
		_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

		account := testutil.GetValidAccount().ToDTO()
		account.Password = "test"
		_, err := deps.Domains().Accounts().CreateAccount(context.Background(), account)
		require.NoError(t, err)

		return deps
	}

	login := func(deps model.Dependencies, username, password, remoteAddr string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"username": %q, "password": %q}`, username, password)
		return testutil.PerformRequest(deps, HandleLogin, "POST", "/login",
			testutil.WithBody(body),
			testutil.WithRemoteAddr(remoteAddr),
		)
	}

	t.Run("locks after max failures and recovers after cooldown", func(t *testing.T) {
		deps := setup(t, "3", "1m")
		limiter := deps.LoginRateLimiter()
		require.True(t, limiter.Enabled())

		current := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		limiter.SetClock(func() time.Time { return current })

		source := "10.0.0.1:1234"

		// Each failed attempt consumes one slot
		for i := 1; i <= 3; i++ {
			w := login(deps, "test", "wrong", source)
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Equal(t, i, limiter.Failures("test", "10.0.0.1"))
		}
		require.True(t, limiter.Locked("test", "10.0.0.1"))

		// Further attempts are rejected without consuming more slots
		w := login(deps, "test", "wrong", source)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Equal(t, 3, limiter.Failures("test", "10.0.0.1"))

		// Even the correct password is rejected during the cooldown
		w = login(deps, "test", "test", source)
		require.Equal(t, http.StatusBadRequest, w.Code)

		// After the cooldown the correct password works and resets the counter
		current = current.Add(61 * time.Second)
		w = login(deps, "test", "test", source)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, 0, limiter.Failures("test", "10.0.0.1"))
		require.False(t, limiter.Locked("test", "10.0.0.1"))
	})

	t.Run("unknown accounts get the same external response", func(t *testing.T) {
		deps := setup(t, "2", "1m")
		source := "10.0.0.1:1234"

		known := login(deps, "test", "wrong", source)
		unknown := login(deps, "ghost", "wrong", source)
		require.Equal(t, known.Code, unknown.Code)
		require.Equal(t, known.Body.String(), unknown.Body.String())

		// A locked identity is indistinguishable from a regular failure
		login(deps, "ghost", "wrong", source)
		require.True(t, deps.LoginRateLimiter().Locked("ghost", "10.0.0.1"))
		locked := login(deps, "ghost", "wrong", source)
		require.Equal(t, known.Code, locked.Code)
		require.Equal(t, known.Body.String(), locked.Body.String())
	})

	t.Run("limit is applied per username and source", func(t *testing.T) {
		deps := setup(t, "2", "1m")
		limiter := deps.LoginRateLimiter()
		sourceA := "10.0.0.1:1234"
		sourceB := "10.0.0.2:1234"

		// Lock the identity from source A
		login(deps, "test", "wrong", sourceA)
		login(deps, "test", "wrong", sourceA)
		require.True(t, limiter.Locked("test", "10.0.0.1"))

		// The same account can still log in from another source
		w := login(deps, "test", "test", sourceB)
		require.Equal(t, http.StatusOK, w.Code)

		// The success only reset that identity: source A is still locked
		require.True(t, limiter.Locked("test", "10.0.0.1"))
		w = login(deps, "test", "test", sourceA)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("concurrent failed logins cannot bypass the threshold", func(t *testing.T) {
		deps := setup(t, "5", "1m")
		limiter := deps.LoginRateLimiter()
		source := "10.0.0.1:1234"

		const attempts = 20
		var wg sync.WaitGroup
		codes := make(chan int, attempts)
		for i := 0; i < attempts; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes <- login(deps, "test", "wrong", source).Code
			}()
		}
		wg.Wait()
		close(codes)

		for code := range codes {
			require.Equal(t, http.StatusBadRequest, code)
		}

		// Exactly maxFailures credential checks were consumed, no more
		require.Equal(t, 5, limiter.Failures("test", "10.0.0.1"))
		require.True(t, limiter.Locked("test", "10.0.0.1"))

		w := login(deps, "test", "test", source)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("tokens and existing sessions are not affected", func(t *testing.T) {
		deps := setup(t, "1", "1m")
		source := "10.0.0.1:1234"

		// Lock the identity
		login(deps, "test", "wrong", source)
		require.True(t, deps.LoginRateLimiter().Locked("test", "10.0.0.1"))

		account, err := deps.Domains().Accounts().GetAccountByUsername(context.Background(), "test")
		require.NoError(t, err)

		// API token verification still works
		token, err := deps.Domains().Auth().CreateTokenForAccount(account, time.Now().Add(time.Hour))
		require.NoError(t, err)
		_, err = deps.Domains().Auth().CheckToken(context.Background(), token)
		require.NoError(t, err)

		// Existing session endpoints still work
		w := testutil.PerformRequest(deps, HandleGetMe, "GET", "/me", testutil.WithAccount(account))
		require.Equal(t, http.StatusOK, w.Code)
		w = testutil.PerformRequest(deps, HandleRefreshToken, "POST", "/refresh", testutil.WithAccount(account))
		require.Equal(t, http.StatusAccepted, w.Code)
	})
}

func TestHandleRefreshToken(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	t.Run("requires authentication", func(t *testing.T) {
		w := testutil.PerformRequest(deps, HandleRefreshToken, "POST", "/refresh")
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("successful refresh", func(t *testing.T) {
		account := testutil.GetValidAccount().ToDTO()
		account.Password = "test"
		_, err := deps.Domains().Accounts().CreateAccount(context.Background(), account)
		require.NoError(t, err)

		w := testutil.PerformRequest(deps, HandleRefreshToken, "POST", "/refresh", testutil.WithAccount(&account))
		require.Equal(t, http.StatusAccepted, w.Code)

		response := testutil.NewTestResponseFromRecorder(w)
		response.AssertOk(t)
		response.AssertMessageJSONKeyValue(t, "token", func(t *testing.T, value any) {
			require.NotEmpty(t, value)
		})
		response.AssertMessageJSONKeyValue(t, "expires", func(t *testing.T, value any) {
			require.NotZero(t, value)
		})
	})
}

func TestHandleGetMe(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	t.Run("requires authentication", func(t *testing.T) {
		c, w := testutil.NewTestWebContext()
		HandleGetMe(deps, c)
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("returns user info", func(t *testing.T) {
		c, w := testutil.NewTestWebContext()
		testutil.SetFakeUser(c)
		HandleGetMe(deps, c)
		require.Equal(t, http.StatusOK, w.Code)

		response := testutil.NewTestResponseFromRecorder(w)
		response.AssertOk(t)
		response.AssertMessageJSONKeyValue(t, "username", func(t *testing.T, value any) {
			require.Equal(t, "user", value)
		})
		response.AssertMessageJSONKeyValue(t, "owner", func(t *testing.T, value any) {
			require.False(t, value.(bool))
		})
	})

	t.Run("returns admin info", func(t *testing.T) {
		c, w := testutil.NewTestWebContext()
		testutil.SetFakeAdmin(c)
		HandleGetMe(deps, c)
		require.Equal(t, http.StatusOK, w.Code)

		response := testutil.NewTestResponseFromRecorder(w)
		response.AssertOk(t)
		response.AssertMessageJSONKeyValue(t, "username", func(t *testing.T, value any) {
			require.Equal(t, "user", value)
		})
		response.AssertMessageJSONKeyValue(t, "owner", func(t *testing.T, value any) {
			require.True(t, value.(bool))
		})
	})
}

func TestHandleUpdateLoggedAccount(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	account, err := deps.Domains().Accounts().CreateAccount(context.Background(), model.AccountDTO{
		Username: "shiori",
		Password: "gopher",
		Owner:    model.Ptr(true),
		Config: model.Ptr(model.UserConfig{
			ShowId:        true,
			ListMode:      true,
			HideThumbnail: true,
			HideExcerpt:   true,
			KeepMetadata:  true,
			UseArchive:    true,
			CreateEbook:   true,
			MakePublic:    true,
		}),
	})
	require.NoError(t, err)

	t.Run("requires authentication", func(t *testing.T) {
		c, w := testutil.NewTestWebContext()
		HandleUpdateLoggedAccount(deps, c)
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("invalid json payload", func(t *testing.T) {
		body := `invalid json`
		w := testutil.PerformRequest(deps, HandleUpdateLoggedAccount, "PATCH", "/account", testutil.WithBody(body), testutil.WithAccount(account))
		require.Equal(t, http.StatusInternalServerError, w.Code)
	})

	t.Run("missing old password", func(t *testing.T) {
		body := `{"new_password": "newpass"}`
		w := testutil.PerformRequest(deps, HandleUpdateLoggedAccount, "PATCH", "/account", testutil.WithBody(body), testutil.WithAccount(account))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("incorrect old password", func(t *testing.T) {
		body := `{
			"old_password": "wrong",
			"new_password": "newpass"
		}`
		w := testutil.PerformRequest(deps, HandleUpdateLoggedAccount, "PATCH", "/account", testutil.WithBody(body), testutil.WithAccount(account))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("successful update", func(t *testing.T) {
		body := `{
			"old_password": "gopher",
			"new_password": "newpass",
			"config": {
				"ShowId": true,
				"ListMode": true
			}
		}`
		w := testutil.PerformRequest(deps, HandleUpdateLoggedAccount, "PATCH", "/account", testutil.WithBody(body), testutil.WithAccount(account))
		require.Equal(t, http.StatusOK, w.Code)

		response := testutil.NewTestResponseFromRecorder(w)
		response.AssertOk(t)
		response.AssertMessageJSONKeyValue(t, "username", func(t *testing.T, value any) {
			require.Equal(t, "shiori", value)
		})
		response.AssertMessageJSONKeyValue(t, "config", func(t *testing.T, value any) {
			config := value.(map[string]any)
			require.True(t, config["ShowId"].(bool))
			require.True(t, config["ListMode"].(bool))
		})
	})
}

func TestHandleLogout(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	t.Run("requires authentication", func(t *testing.T) {
		c, w := testutil.NewTestWebContext()
		HandleLogout(deps, c)
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("successful logout", func(t *testing.T) {
		c, w := testutil.NewTestWebContext()
		testutil.SetFakeUser(c)
		HandleLogout(deps, c)
		require.Equal(t, http.StatusOK, w.Code)
	})
}
