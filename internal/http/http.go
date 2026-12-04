package http

import (
	"errors"
	"net/http"

	"github.com/go-shiori/shiori/internal/http/webcontext"
	"github.com/go-shiori/shiori/internal/model"
)

// ToHTTPHandler converts a model.HttpHandler to http.HandlerFunc with dependencies and middlewares
func ToHTTPHandler(deps model.Dependencies, h model.HttpHandler, middlewares ...model.HttpMiddleware) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := webcontext.NewWebContext(w, r)

		// Execute OnRequest middlewares
		for i, m := range middlewares {
			if err := m.OnRequest(deps, c); err != nil {
				// The middleware already wrote a response: run the OnResponse
				// chain of the middlewares that already ran (some buffer the
				// response writer and need to flush it) and stop the pipeline
				if errors.Is(err, model.ErrRequestHandled) {
					for j := i; j >= 0; j-- {
						if err := middlewares[j].OnResponse(deps, c); err != nil {
							deps.Logger().WithError(err).Error("middleware error in response")
						}
					}
					return
				}
				// Handle middleware error
				deps.Logger().WithError(err).Error("middleware error in request")
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
		}

		// Execute handler
		h(deps, c)

		// Execute OnResponse middlewares in reverse order
		for i := len(middlewares) - 1; i >= 0; i-- {
			m := middlewares[i]
			if err := m.OnResponse(deps, c); err != nil {
				deps.Logger().WithError(err).Error("middleware error in response")
				return
			}
		}
	}
}
