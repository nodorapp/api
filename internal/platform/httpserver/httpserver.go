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
// ones sentryhttp reports and re-panics), request id, then structured
// request logging.
func New(addr string, next http.Handler, logger *slog.Logger) *http.Server {
	handler := Recover(logger)(RequestID(Logging(logger)(next)))

	return &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
}
