// Package openapi rejects requests that do not match an OpenAPI 3 spec,
// before they reach a handler.
//
// It is a copy of the validator used in the dan-cm service, with the logger
// passed in instead of read from a global.
package openapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
)

// ErrorFunc writes the error response for a rejected request. message is a
// short, client-safe description of what was wrong.
type ErrorFunc func(w http.ResponseWriter, status int, message string)

// Validator matches requests to operations in the spec and checks their
// parameters and bodies. Handlers still enforce business rules.
type Validator struct {
	logger  *slog.Logger
	router  routers.Router
	onError ErrorFunc
}

// Load reads the spec at specPath. onError writes every rejection.
func Load(logger *slog.Logger, specPath string, onError ErrorFunc) (*Validator, error) {
	path, err := resolvePath(specPath)
	if err != nil {
		return nil, err
	}

	// Keep client-facing validation errors short (no schema/value dumps).
	openapi3.SchemaErrorDetailsDisabled = true

	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("load openapi %s: %w", path, err)
	}
	// Match paths from "/" — ignore servers.url host/port from the spec.
	doc.Servers = nil

	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		return nil, fmt.Errorf("openapi router: %w", err)
	}
	logger.Info("openapi loaded", "path", path)
	return &Validator{logger: logger, router: router, onError: onError}, nil
}

func resolvePath(specPath string) (string, error) {
	candidates := []string{specPath}
	if specPath == "" || specPath == "openapi.yaml" {
		candidates = []string{
			"openapi.yaml",
			filepath.Join("..", "openapi.yaml"),
			filepath.Join("..", "..", "openapi.yaml"),
			filepath.Join("..", "..", "..", "openapi.yaml"),
			filepath.Join("..", "..", "..", "..", "openapi.yaml"),
		}
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err != nil {
			continue
		}
		if abs, err := filepath.Abs(c); err == nil {
			return abs, nil
		}
		return c, nil
	}
	return "", fmt.Errorf("openapi.yaml not found (tried %v)", candidates)
}

// Middleware rejects requests that match no operation (404) or fail
// validation (400). Security schemes in the spec are not checked here;
// authentication is a separate middleware.
func (v *Validator) Middleware(next http.Handler) http.Handler {
	opts := &openapi3filter.Options{
		AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, pathParams, err := v.router.FindRoute(r)
		if err != nil {
			v.logger.Warn("openapi route not found",
				"method", r.Method,
				"path", r.URL.Path,
				"err", err,
			)
			v.onError(w, http.StatusNotFound, "not found")
			return
		}

		err = openapi3filter.ValidateRequest(r.Context(), &openapi3filter.RequestValidationInput{
			Request:    r,
			PathParams: pathParams,
			Route:      route,
			Options:    opts,
		})
		if err != nil {
			v.logger.Warn("openapi request validation failed",
				"method", r.Method,
				"path", r.URL.Path,
				"err", err,
			)
			v.onError(w, http.StatusBadRequest, errorMessage(err))
			return
		}

		next.ServeHTTP(w, r)
	})
}

// errorMessage turns kin-openapi validation errors into a short client message.
func errorMessage(err error) string {
	if err == nil {
		return "invalid request"
	}

	var reqErr *openapi3filter.RequestError
	if errors.As(err, &reqErr) {
		if reqErr.Err != nil {
			err = reqErr.Err
		} else if reqErr.Reason != "" {
			return reqErr.Reason
		}
	}

	var multi openapi3.MultiError
	if errors.As(err, &multi) && len(multi) > 0 {
		return errorMessage(multi[0])
	}

	var schemaErr *openapi3.SchemaError
	if errors.As(err, &schemaErr) {
		reason := schemaErr.Reason
		if reason == "" {
			reason = "does not match schema"
		}
		if ptr := schemaErr.JSONPointer(); len(ptr) > 0 {
			return fmt.Sprintf("%s: %s", strings.Join(ptr, "/"), reason)
		}
		return reason
	}

	var parseErr *openapi3filter.ParseError
	if errors.As(err, &parseErr) && parseErr.Reason != "" {
		return parseErr.Reason
	}

	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	if msg == "" {
		return "invalid request"
	}
	return msg
}
