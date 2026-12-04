package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestHandleLiveness(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	t.Run("returns build info", func(t *testing.T) {
		c, w := testutil.NewTestWebContext()
		HandleLiveness(deps, c)

		response := testutil.NewTestResponseFromRecorder(w)
		response.AssertOk(t)
		response.AssertMessageJSONContains(t, `{"version":"dev","commit":"none","date":"unknown"}`)
	})

	t.Run("handles without auth", func(t *testing.T) {
		// Test that liveness check works without authentication
		c, w := testutil.NewTestWebContext()
		HandleLiveness(deps, c)

		response := testutil.NewTestResponseFromRecorder(w)
		response.AssertOk(t)
	})
}

func TestHandleReadiness(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	t.Run("reports ready once initialized", func(t *testing.T) {
		deps.SetReady(true)

		c, w := testutil.NewTestWebContext()
		HandleReadiness(deps, c)

		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"ready"`)
	})

	t.Run("does not report success while waiting for the database", func(t *testing.T) {
		deps.SetReady(false)
		t.Cleanup(func() { deps.SetReady(true) })

		c, w := testutil.NewTestWebContext()
		HandleReadiness(deps, c)

		require.Equal(t, http.StatusServiceUnavailable, w.Code)
		require.Contains(t, w.Body.String(), `"not ready"`)
	})

	t.Run("liveness keeps reporting success while not ready", func(t *testing.T) {
		deps.SetReady(false)
		t.Cleanup(func() { deps.SetReady(true) })

		c, w := testutil.NewTestWebContext()
		HandleLiveness(deps, c)

		require.Equal(t, http.StatusOK, w.Code)
	})
}
