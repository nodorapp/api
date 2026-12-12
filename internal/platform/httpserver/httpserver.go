package httpserver

import (
	"log/slog"
	"net/http"
	"time"
)

// New builds the HTTP server for the given mux, wrapping it with the
// standard middleware stack: panic recovery (outermost, so it catches
// panics anywhere below it), request id, then structured request logging.
func New(addr string, mux *http.ServeMux, logger *slog.Logger) *http.Server {
	handler := Recover(logger)(RequestID(Logging(logger)(mux)))

	return &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
}
