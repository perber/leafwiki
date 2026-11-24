package http

import (
	"bufio"
	"net"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Router is what NewRouter builds: the gin engine, reachable only through
// ServeHTTP and Handler, which refuse redirects below capability prefixes
// (gin writes them before any middleware runs), so nothing can serve the
// engine past that guard.
type Router struct {
	engine       *gin.Engine
	capabilities *capabilityPrefixes
	notFound     func(http.ResponseWriter)
}

// ServeHTTP serves req through the engine (see refuseCapabilityRedirects).
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.refuseCapabilityRedirects(r.engine, w, req)
}

// Handler returns the engine's handler (h2c-aware, see gin.Engine.Handler)
// behind the same guard as ServeHTTP.
func (r *Router) Handler() http.Handler {
	next := r.engine.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.refuseCapabilityRedirects(next, w, req)
	})
}

// Routes lists the registered routes (see gin.Engine.Routes).
func (r *Router) Routes() gin.RoutesInfo {
	return r.engine.Routes()
}

// refuseCapabilityRedirects keeps every request below a capability prefix
// from being redirected. gin's trailing-slash redirect (at any node of the
// route tree, not only at routes) answers before any middleware and copies
// the URL, secret included, into Location and the body. Such an answer is
// replaced by the hardened 404 of an unmatched path (ADR-0019). Other paths
// are served untouched.
func (r *Router) refuseCapabilityRedirects(next http.Handler, w http.ResponseWriter, req *http.Request) {
	if r.capabilities.match(req.URL.Path) == "" {
		next.ServeHTTP(w, req)
		return
	}
	next.ServeHTTP(&redirectRefuser{ResponseWriter: w, notFound: r.notFound}, req)
}

// redirectRefuser turns a redirect status into notFound with the capability
// headers and no Location, and drops the redirect's body. Every other
// response, 304 Not Modified included, passes through.
type redirectRefuser struct {
	http.ResponseWriter
	notFound func(http.ResponseWriter)
	started  bool // a status or body went out
	refused  bool
}

func (w *redirectRefuser) WriteHeader(code int) {
	if w.refused {
		return
	}
	if !w.started && isRedirect(code) {
		w.refused = true
		h := w.Header()
		h.Del("Location")
		setCapabilityHeaders(h)
		w.notFound(w.ResponseWriter)
		return
	}
	if code >= http.StatusOK {
		// An informational status (103 Early Hints) still leaves the final
		// status open, so a redirect after it is refused too.
		w.started = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *redirectRefuser) Write(b []byte) (int, error) {
	if w.refused {
		return len(b), nil
	}
	w.started = true
	return w.ResponseWriter.Write(b)
}

// Flush passes through, so streamed responses keep working.
func (w *redirectRefuser) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack passes through: gin's writer asserts it on the writer it wraps,
// without checking, for websockets below a capability prefix.
func (w *redirectRefuser) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

// CloseNotify passes through for the same reason (gin's c.Stream uses it);
// without support underneath, the channel never fires.
func (w *redirectRefuser) CloseNotify() <-chan bool {
	//nolint:staticcheck // gin still calls the deprecated http.CloseNotifier
	if n, ok := w.ResponseWriter.(http.CloseNotifier); ok {
		return n.CloseNotify()
	}
	return make(chan bool)
}

// Unwrap gives http.ResponseController the underlying writer.
func (w *redirectRefuser) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}
