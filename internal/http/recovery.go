package http

import (
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/gin-gonic/gin"
)

// recoverPanics answers a panicking handler with 500 and logs the panic as
// one structured line. It replaces gin's recovery, which dumps the request
// line and headers into the error log: a capability URL would put its secret
// there (ADR-0019). The path is logged as the access log shows it.
//
// A connection that broke while the response was written keeps gin's
// handling: nothing is written, and only a warning is logged.
func recoverPanics(capabilities *capabilityPrefixes) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			method, path := c.Request.Method, loggedPath(c, capabilities)
			if err, ok := rec.(error); ok && isBrokenConnection(err) {
				slog.Default().Warn("connection broken", "method", method, "path", path)
				_ = c.Error(err)
				c.Abort()
				return
			}
			slog.Default().Error("panic recovered", "method", method, "path", path, "panic", rec, "stack", string(debug.Stack()))
			c.AbortWithStatus(http.StatusInternalServerError)
		}()
		c.Next()
	}
}

// isBrokenConnection reports the errors that mean a dead connection rather
// than a bug: an aborted handler, or one of the platform's write errors for a
// client that went away (brokenConnectionErrnos, per OS).
func isBrokenConnection(err error) bool {
	if errors.Is(err, http.ErrAbortHandler) {
		return true
	}
	for _, errno := range brokenConnectionErrnos {
		if errors.Is(err, errno) {
			return true
		}
	}
	return false
}
