package api

import (
	"github.com/DHRUVA-DPI/dan-common/response"
	"log/slog"
	"net/http"
	"time"
)

// statusRecorder remembers the status code so the logger can print it.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		logger.Info("handled request", "method", r.Method, "path", r.URL.Path,
			"status", rec.status, "took", time.Since(start).String())
	})
}

func recoverPanics(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				logger.Error("panic in handler", "panic", v, "method", r.Method, "path", r.URL.Path)
				response.WriteInternalError(w, nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
