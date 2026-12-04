package middleware

import (
	"net/http"

	"github.com/go-shiori/shiori/internal/http/response"
	"github.com/go-shiori/shiori/internal/model"
)

// ReadinessMiddleware rejects requests with 503 Service Unavailable while the
// application is not ready yet (e.g. still waiting for the database in
// wait-for-database mode). Probe endpoints (liveness/readiness) are registered
// without this middleware so orchestrators can still tell both states apart.
type ReadinessMiddleware struct{}

func NewReadinessMiddleware() *ReadinessMiddleware {
	return &ReadinessMiddleware{}
}

func (m *ReadinessMiddleware) OnRequest(deps model.Dependencies, c model.WebContext) error {
	if deps.IsReady() {
		return nil
	}

	if err := response.SendError(c, http.StatusServiceUnavailable, "service is not ready yet"); err != nil {
		return err
	}
	return model.ErrRequestHandled
}

func (m *ReadinessMiddleware) OnResponse(deps model.Dependencies, c model.WebContext) error {
	return nil
}
