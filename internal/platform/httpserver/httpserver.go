package httpserver

import (
	"log/slog"
	"net/http"
	"time"
)

// New builds the HTTP server for the given handler (typically a
// *http.ServeMux, optionally already wrapped with Sentry's sentryhttp
// middleware), wrapping it with the standard middleware stack: panic
// recovery (outermost, so it catches panics anywhere below it, including
// ones sentryhttp reports and re-panics), request id, structured request
// logging, then CORS (innermost, so it can short-circuit a browser's
// preflight OPTIONS request before it ever reaches the mux, which would
// otherwise answer with its own 405 since routes are registered with a
// specific method per ADR-0028's "POST /auth/login" style patterns).
func New(addr string, next http.Handler, logger *slog.Logger, allowedOrigins []string) *http.Server {
	handler := Recover(logger)(RequestID(Logging(logger)(CORS(allowedOrigins)(next))))

	return &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
}
