package http

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// hardeningWriter sets the capability headers again right before a handler
// writes the status, since http.ServeContent deletes Cache-Control before its
// error answers (416, Go 1.23+) and a handler may clear headers itself
// (ADR-0019). A handler that writes nothing gets its status from gin after
// the chain, past this writer; capabilityGuard covers that case. Everything else, Hijack and
// CloseNotify included, is the wrapped gin writer's.
type hardeningWriter struct {
	gin.ResponseWriter
}

func (w *hardeningWriter) harden() {
	if !w.Written() {
		setCapabilityHeaders(w.Header())
	}
}

func (w *hardeningWriter) WriteHeader(code int) {
	w.harden()
	w.ResponseWriter.WriteHeader(code)
}

func (w *hardeningWriter) WriteHeaderNow() {
	w.harden()
	w.ResponseWriter.WriteHeaderNow()
}

func (w *hardeningWriter) Write(b []byte) (int, error) {
	w.harden()
	return w.ResponseWriter.Write(b)
}

func (w *hardeningWriter) WriteString(s string) (int, error) {
	w.harden()
	return w.ResponseWriter.WriteString(s)
}

// Flush hardens first: gin's Flush writes the status through its own
// WriteHeaderNow, past the override above.
func (w *hardeningWriter) Flush() {
	w.harden()
	w.ResponseWriter.Flush()
}

// Unwrap gives http.ResponseController the wrapped writer.
func (w *hardeningWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
