package middleware

import (
	"context"
	"net/http"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestReadinessMiddleware(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)
	middleware := NewReadinessMiddleware()

	t.Run("passes requests through when ready", func(t *testing.T) {
		deps.SetReady(true)

		c, _ := testutil.NewTestWebContext()
		err := middleware.OnRequest(deps, c)
		require.NoError(t, err)
	})

	t.Run("rejects requests with 503 while not ready", func(t *testing.T) {
		deps.SetReady(false)
		t.Cleanup(func() { deps.SetReady(true) })

		c, w := testutil.NewTestWebContext()
		err := middleware.OnRequest(deps, c)

		require.ErrorIs(t, err, model.ErrRequestHandled)
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
		require.Contains(t, w.Body.String(), "not ready")
	})
}
